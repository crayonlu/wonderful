package wfprovider

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/zendev-sh/goai"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

func mapProviderError(err error) *wfcore.WFError {
	if err == nil {
		return nil
	}
	var wfe *wfcore.WFError
	if errors.As(err, &wfe) {
		// Already a typed WF error (e.g. WF2004 incomplete stream); never lose
		// its code behind a generic retry-exhausted wrapper.
		return wfe
	}
	if isQuotaError(err) {
		return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_quota_fail_fast", Msg: err.Error(), Hint: "quota/billing: do not retry"}
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		lower := strings.ToLower(api.Message)
		switch {
		case api.StatusCode == 429 && (strings.Contains(lower, "quota") || strings.Contains(lower, "billing") || strings.Contains(lower, "free_campaign_global_limit")):
			return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_quota_fail_fast", Msg: api.Message, Hint: "quota/billing: do not retry"}
		case api.StatusCode >= 500 || api.IsRetryable:
			return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: api.Message, Hint: "retries exhausted"}
		case api.StatusCode == 400 && (strings.Contains(lower, "invalid") || strings.Contains(lower, "json")):
			return &wfcore.WFError{Code: wfcore.WF2003, Op: "provider_argument_rejected", Msg: api.Message, Hint: "repair or reject tool arguments"}
		default:
			return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: api.Message, Hint: "retries exhausted"}
		}
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "retired"):
		return &wfcore.WFError{Code: wfcore.WF2005, Op: "provider_retired_model", Msg: err.Error(), Hint: "choose a non-retired model"}
	case strings.Contains(lower, "quota") || strings.Contains(lower, "billing"):
		return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_quota_fail_fast", Msg: err.Error(), Hint: "quota/billing: do not retry"}
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "connection"), strings.Contains(lower, "unreachable"):
		return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: err.Error(), Hint: "retries exhausted"}
	default:
		return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: err.Error(), Hint: "retries exhausted"}
	}
}

// retryableError reports whether the typed policy retries err. Quota and
// billing failures never retry; transport, 5xx, 429 rate limits and truncated
// streams do.
func retryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if isQuotaError(err) {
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

// isQuotaError is the single quota/billing classifier shared by the retry
// policy and the error mapper.
func isQuotaError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	var api *goai.APIError
	if errors.As(err, &api) {
		if api.StatusCode == 429 {
			lower := strings.ToLower(api.Message)
			return strings.Contains(lower, "quota") || strings.Contains(lower, "billing") ||
				strings.Contains(lower, "free_campaign_global_limit")
		}
		return false
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "quota") || strings.Contains(lower, "billing")
}

// backoff sleeps before attempt n (1-based): exponential growth capped at 8s,
// overridden by a Retry-After header when the provider sends one.
func backoff(ctx context.Context, err error, attempt int) error {
	d := 500 * time.Millisecond << min(attempt-1, 4)
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		for k, v := range api.ResponseHeaders {
			if !strings.EqualFold(k, "Retry-After") {
				continue
			}
			if secs, perr := strconv.Atoi(strings.TrimSpace(v)); perr == nil && secs >= 0 {
				d = time.Duration(secs) * time.Second
			}
			break
		}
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
