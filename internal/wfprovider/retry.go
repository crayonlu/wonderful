package wfprovider

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zendev-sh/goai"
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
	if d <= 0 {
		return ctx.Err()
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

// retryableError reports whether the typed policy retries err. Auth, quota and
// billing failures never retry; transport, 5xx, 429 rate limits (including
// campaign/global limits) and truncated streams do.
func retryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if isAuthError(err) || isQuotaError(err) {
		return false
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		return api.IsRetryable || api.StatusCode >= 500 || api.StatusCode == 429
	}
	lower := strings.ToLower(err.Error())
	for _, s := range []string{"timeout", "connection", "unreachable", "unexpected eof", "stream", "broken pipe", "reset by peer"} {
		if strings.Contains(lower, s) {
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
	text := classifyText(err)
	if hasPermanentQuotaMarker(text) {
		return true
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		return false
	}
	return strings.Contains(text, "quota") || strings.Contains(text, "billing")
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
	if errors.As(err, &api) && api.StatusCode == 429 {
		return true
	}
	text := classifyText(err)
	return strings.Contains(text, "rate_limit") || strings.Contains(text, "free_campaign_global_limit")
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
	cap := backoffCap5xx
	if isRateLimitError(err) {
		base = backoffBase429
		cap = backoffCap429
	}
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 4 {
		shift = 4
	}
	d := base << shift
	if d > cap {
		d = cap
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
		if v, perr := strconv.ParseInt(strings.TrimSpace(ms), 10, 64); perr == nil && v > 0 {
			return time.Duration(v) * time.Millisecond
		}
	}
	raw, ok := headerValue(api.ResponseHeaders, "retry-after")
	if !ok {
		return 0
	}
	raw = strings.TrimSpace(raw)
	if secs, perr := strconv.Atoi(raw); perr == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if date, perr := http.ParseTime(raw); perr == nil {
		if delay := time.Until(date); delay > 0 {
			return delay
		}
	}
	return 0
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
