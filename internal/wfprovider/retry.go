package wfprovider

import (
	"context"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zendev-sh/goai"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const (
	retryAfterCap     = 30 * time.Second
	backoffCap5xx     = 8 * time.Second
	backoffCap429     = 16 * time.Second
	backoffBase5xx    = 500 * time.Millisecond
	backoffBase429    = 1 * time.Second
	backoffJitterLow  = 0.75
	backoffJitterSpan = 0.5
)

var (
	sleepMu sync.Mutex
	sleepFn = defaultSleep
)

// SetBackoffForTest replaces the retry sleep. Pass nil to restore the default.
// Tests use it to record delays without waiting in real time.
func SetBackoffForTest(fn func(context.Context, time.Duration) error) (restore func()) {
	sleepMu.Lock()
	prev := sleepFn
	if fn == nil {
		sleepFn = defaultSleep
	} else {
		sleepFn = fn
	}
	sleepMu.Unlock()
	return func() {
		sleepMu.Lock()
		sleepFn = prev
		sleepMu.Unlock()
	}
}

func currentSleep() func(context.Context, time.Duration) error {
	sleepMu.Lock()
	defer sleepMu.Unlock()
	return sleepFn
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryableError reports whether the typed policy retries err. Auth, quota,
// billing, context-overflow and caller-cancellation failures never retry;
// transport/EOF resets, 408/429/5xx (including 529 overloaded), transient
// in-band SSE errors, and truncated streams (before any output) do.
func retryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var overflow *goai.ContextOverflowError
	if errors.As(err, &overflow) {
		return false
	}
	var panicErr *goai.PanicError
	if errors.As(err, &panicErr) {
		return false
	}
	if isAuthError(err) || isQuotaError(err) {
		return false
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		if api.IsRetryable || api.StatusCode >= 500 ||
			api.StatusCode == http.StatusTooManyRequests ||
			api.StatusCode == http.StatusRequestTimeout {
			return true
		}
		// In-band SSE error events carry StatusCode == 0; retry only known
		// transient rate-limit / overload / server-error markers.
		if api.StatusCode == 0 {
			return isRateLimitError(err) || isTransientStreamError(classifyText(err))
		}
		return false
	}
	if wfcore.CodeOf(err) == wfcore.WF2004 {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	if strings.HasSuffix(lower, ": eof") {
		return true
	}
	for _, s := range []string{
		"timeout",
		"connection",
		"unreachable",
		"unexpected eof",
		"broken pipe",
		"reset by peer",
		"http2: response body closed",
		"goaway",
		"stream error:",
	} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func isTransientStreamError(text string) bool {
	for _, s := range []string{
		"overloaded",
		"server_error",
		"internal_error",
		"internal server error",
		"service unavailable",
		"service_unavailable",
		"temporarily unavailable",
		"bad gateway",
		"gateway timeout",
		"try again",
	} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

func isAuthError(err error) bool {
	var api *goai.APIError
	if !errors.As(err, &api) {
		return false
	}
	return api.StatusCode == http.StatusUnauthorized || api.StatusCode == http.StatusForbidden
}

// isQuotaError is the single quota/billing classifier shared by the retry
// policy and the error mapper. Transient 429 rate limits, including
// free_campaign_global_limit and rate_limit_exceeded, are not quota errors.
func isQuotaError(err error) bool {
	if err == nil {
		return false
	}
	return hasPermanentQuotaMarker(classifyText(err))
}

func classifyText(err error) string {
	var api *goai.APIError
	if errors.As(err, &api) {
		return strings.ToLower(api.Message + " " + api.ResponseBody)
	}
	return strings.ToLower(err.Error())
}

func hasPermanentQuotaMarker(text string) bool {
	for _, s := range []string{
		"insufficient_quota",
		"billing_not_active",
		"billing_hard_limit",
		"exceeded your current quota",
		"quota exceeded",
		"quota",
		"billing",
	} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

func isRateLimitError(err error) bool {
	var api *goai.APIError
	if errors.As(err, &api) && api.StatusCode == http.StatusTooManyRequests {
		return true
	}
	text := classifyText(err)
	return strings.Contains(text, "rate_limit") ||
		strings.Contains(text, "free_campaign_global_limit") ||
		strings.Contains(text, "too many requests")
}

// backoff sleeps before attempt n (1-based). Rate limits use a longer
// exponential schedule than 5xx. Retry-After / retry-after-ms override the
// schedule when present, capped so a single wait cannot stall the turn.
func backoff(ctx context.Context, err error, attempt int) error {
	d := backoffDelay(err, attempt)
	return currentSleep()(ctx, d)
}

func backoffDelay(err error, attempt int) time.Duration {
	if d := retryAfterDelay(err); d > 0 {
		if d > retryAfterCap {
			return retryAfterCap
		}
		return d
	}
	base := backoffBase5xx
	limit := backoffCap5xx
	if isRateLimitError(err) {
		base = backoffBase429
		limit = backoffCap429
	}
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 4 {
		shift = 4
	}
	d := base << shift
	if d > limit {
		d = limit
	}
	jitter := backoffJitterLow + rand.Float64()*backoffJitterSpan
	d = time.Duration(float64(d) * jitter)
	if d < time.Millisecond {
		d = time.Millisecond
	}
	return d
}

func retryAfterDelay(err error) time.Duration {
	var api *goai.APIError
	if !errors.As(err, &api) || api.ResponseHeaders == nil {
		return 0
	}
	if ms, ok := headerValue(api.ResponseHeaders, "retry-after-ms"); ok {
		if d := parseCappedDuration(ms, time.Millisecond, retryAfterCap); d > 0 {
			return d
		}
	}
	raw, ok := headerValue(api.ResponseHeaders, "retry-after")
	if !ok {
		return 0
	}
	raw = strings.TrimSpace(raw)
	if d := parseCappedDuration(raw, time.Second, retryAfterCap); d > 0 {
		return d
	}
	if date, perr := http.ParseTime(raw); perr == nil {
		if delay := time.Until(date); delay > 0 {
			if delay > retryAfterCap {
				return retryAfterCap
			}
			return delay
		}
	}
	return 0
}

// parseCappedDuration parses a positive integer or fractional count of unit
// and caps it at max before converting to time.Duration to prevent int64
// overflow on huge header values.
func parseCappedDuration(raw string, unit, max time.Duration) time.Duration {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	maxUnits := float64(max) / float64(unit)
	if v >= maxUnits {
		return max
	}
	d := time.Duration(v * float64(unit))
	if d < time.Millisecond {
		return time.Millisecond
	}
	return d
}

func headerValue(h map[string]string, key string) (string, bool) {
	if v, ok := h[key]; ok {
		return v, true
	}
	for k, v := range h {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return "", false
}
