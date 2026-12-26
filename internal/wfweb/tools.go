package wfweb

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const fetchSchema = `{
  "type":"object",
  "properties":{
    "url":{"type":"string","description":"Absolute http(s) URL to fetch."},
    "max_chars":{"type":"integer","minimum":1,"description":"Optional cap on returned markdown characters."}
  },
  "required":["url"],"additionalProperties":false
}`

const searchSchemaTemplate = `{
  "type":"object",
  "properties":{
    "query":{"type":"string","description":"Search query."},
    "max_results":{"type":"integer","minimum":1,"maximum":25},
    "allowed_domains":{"type":"array","items":{"type":"string"},"description":"Keep only results from these hosts."}%s
  },
  "required":["query"],"additionalProperties":false
}`

// FetchTool is the model-facing web_fetch tool.
type FetchTool struct{ F *Fetcher }

func (FetchTool) Schema() json.RawMessage { return json.RawMessage(fetchSchema) }
func (FetchTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (FetchTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapNetEgress }
func (FetchTool) IsReadOnly() bool                          { return true }
func (FetchTool) RequiresUserInteraction() bool             { return false }

func (t FetchTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req FetchReq
	if err := json.Unmarshal(args, &req); err != nil {
		return webResult(wfcore.WF3812, err.Error()), nil
	}
	out, err := t.F.Fetch(ctx, req)
	if err != nil {
		return webResult(wfcore.CodeOf(err), err.Error()), nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return webResult(wfcore.WF3812, err.Error()), nil
	}
	return &wfcore.ToolResult{Content: string(b)}, nil
}

// SearchTool is the model-facing web_search tool.
type SearchTool struct {
	S     *SearchService
	Names []string
}

func (t SearchTool) Schema() json.RawMessage {
	extra := ""
	if len(t.Names) > 1 {
		enum, _ := json.Marshal(t.Names)
		extra = fmt.Sprintf(`,
    "provider":{"type":"string","enum":%s,"description":"Configured provider to use."}`, enum)
	}
	return json.RawMessage(fmt.Sprintf(searchSchemaTemplate, extra))
}
func (SearchTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (SearchTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapNetEgress }
func (SearchTool) IsReadOnly() bool                          { return true }
func (SearchTool) RequiresUserInteraction() bool             { return false }

type searchArgs struct {
	Query          string   `json:"query"`
	MaxResults     int      `json:"max_results,omitempty"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
	Provider       string   `json:"provider,omitempty"`
}

func (t SearchTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var a searchArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return webResult(wfcore.WF3812, err.Error()), nil
	}
	out, err := t.S.Search(ctx, a.Provider, wfcore.SearchQuery{
		Query: a.Query, MaxResults: a.MaxResults, AllowedDomains: a.AllowedDomains,
	})
	if err != nil {
		return webResult(wfcore.CodeOf(err), err.Error()), nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return webResult(wfcore.WF3812, err.Error()), nil
	}
	return &wfcore.ToolResult{Content: string(b)}, nil
}

func webResult(code wfcore.WFCode, msg string) *wfcore.ToolResult {
	if code == "" {
		code = wfcore.WF3812
	}
	return &wfcore.ToolResult{Content: fmt.Sprintf("%s: %s", code, msg), IsError: true}
}

func (FetchTool) Description() string {
	return "Fetch a web page and return readable markdown. Input: url."
}

func (SearchTool) Description() string {
	return "Search the web via a configured provider. Input: query."
}
