package wfprovider

import (
	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/googleinteractions"
	"github.com/zendev-sh/goai/provider/pi"
)

// The two exotic wire families live in the local goai fork (issue 0106,
// BF-0106-EXOTIC). Keeping their builders here rather than in kinds.go keeps
// the declarative kind table below the repo's file-size budget.

func buildGoogleInteractions(b BuildInput) (provider.LanguageModel, error) {
	var opts []googleinteractions.Option
	if b.Key != "" {
		opts = append(opts, googleinteractions.WithAPIKey(b.Key))
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, googleinteractions.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, googleinteractions.WithHeaders(b.Spec.Headers))
	}
	return googleinteractions.Chat(b.Spec.Model, opts...), nil
}

func buildPiMessages(b BuildInput) (provider.LanguageModel, error) {
	var opts []pi.Option
	if b.Key != "" {
		opts = append(opts, pi.WithAPIKey(b.Key))
	}
	opts = append(opts, pi.WithBaseURL(b.Spec.BaseURL))
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, pi.WithHeaders(b.Spec.Headers))
	}
	return pi.Chat(b.Spec.Model, opts...), nil
}
