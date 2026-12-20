package wfcore

import "context"

// SearchHit is one normalized web search result. Every search backend is
// mapped onto this shape, so consumers never see a vendor-specific JSON body.
type SearchHit struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// SearchQuery is a normalized search request.
type SearchQuery struct {
	Query          string   `json:"query"`
	MaxResults     int      `json:"max_results"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
}

// SearchResponse is what a SearchProvider returns. Answer is optional (some
// backends synthesize a direct answer); Hits is always the normalized list.
type SearchResponse struct {
	Provider  string      `json:"provider"`
	Answer    string      `json:"answer,omitempty"`
	Hits      []SearchHit `json:"results"`
	Truncated bool        `json:"truncated,omitempty"`
}

// SearchProvider is the vendor-neutral boundary for web search. Implementations
// live in plugins; the tool layer only depends on this interface.
type SearchProvider interface {
	Name() string
	Search(ctx context.Context, q SearchQuery) (SearchResponse, error)
}
