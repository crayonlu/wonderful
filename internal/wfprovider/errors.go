package wfprovider

import (
	"errors"
	"strings"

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
	if isAuthError(err) {
		return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_auth_fail_fast", Msg: err.Error(), Hint: "check API key and credentials: do not retry"}
	}
	if isQuotaError(err) {
		return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_quota_fail_fast", Msg: err.Error(), Hint: "quota/billing: do not retry"}
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		lower := strings.ToLower(api.Message)
		switch {
		case api.StatusCode >= 500 || api.IsRetryable || api.StatusCode == 429:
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
