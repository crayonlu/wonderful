package wftool

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// DefaultFoldThreshold is the number of externally-sourced tools at or above
// which the registry stops putting every schema on the wire and exposes
// search_tools instead (issue 1101 D1). Below the threshold folding costs an
// extra hop for nothing, so it stays off.
const DefaultFoldThreshold = 32

// searchToolName is the synthetic tool that retrieves folded tools.
const searchToolName = "search_tools"

const searchSchema = `{
  "type":"object",
  "description":"Find tools that are not currently listed. Search by what you want to do; matching tools become available on the next step.",
  "properties":{
    "query":{"type":"string","description":"keywords describing the capability you need"},
    "limit":{"type":"integer","minimum":1,"maximum":20}
  },
  "required":["query"],
  "additionalProperties":false
}`

// searchTool implements search_tools against the owning registry.
type searchTool struct{ r *Registry }

func (searchTool) Schema() json.RawMessage { return json.RawMessage(searchSchema) }
func (searchTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (searchTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (searchTool) IsReadOnly() bool                          { return true }
func (searchTool) RequiresUserInteraction() bool             { return false }

func (s searchTool) Description() string {
	return "Search the deferred tool catalog. Matching tools appear in the tool list on the next step."
}

// Invoke scores deferred tools against query, activates the matches and returns
// their full schemas. Activation is what makes them visible to Catalog.
func (s searchTool) Invoke(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var in struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, fmt.Errorf("search_tools: %w", err)
	}
	if in.Limit <= 0 || in.Limit > 20 {
		in.Limit = 8
	}
	matches, total := s.r.search(in.Query, in.Limit)
	payload := struct {
		Tools   []wfcore.ToolDoc `json:"tools"`
		Matched int              `json:"matched"`
		Total   int              `json:"deferred_total"`
	}{Tools: matches, Matched: len(matches), Total: total}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return &wfcore.ToolResult{
			Name: searchToolName,
			Content: fmt.Sprintf(`{"tools":[],"matched":0,"deferred_total":%d,"hint":%q}`,
				total, "no deferred tool matched; try different keywords or call a listed tool"),
		}, nil
	}
	return &wfcore.ToolResult{Name: searchToolName, Content: string(out)}, nil
}

// search scores the deferred set and activates the winners. It returns the
// activated docs (full schema) and the size of the deferred set.
func (r *Registry) search(query string, limit int) ([]wfcore.ToolDoc, int) {
	terms := strings.Fields(strings.ToLower(query))
	r.mu.Lock()

	type scored struct {
		name  string
		score int
	}
	var cand []scored
	for name, src := range r.sources {
		if src == "" || r.activated[name] {
			continue // built-ins are always visible; activated ones are too
		}
		score := scoreTool(terms, name, r.descs[name], src)
		if score > 0 {
			cand = append(cand, scored{name: name, score: score})
		}
	}
	total := r.deferredCountLocked()
	sort.Slice(cand, func(i, j int) bool {
		if cand[i].score != cand[j].score {
			return cand[i].score > cand[j].score
		}
		return cand[i].name < cand[j].name
	})
	if len(cand) > limit {
		cand = cand[:limit]
	}
	out := make([]wfcore.ToolDoc, 0, len(cand))
	names := make([]string, 0, len(cand))
	for _, c := range cand {
		r.activated[c.name] = true
		names = append(names, c.name)
		out = append(out, r.docLocked(c.name))
	}
	hook := r.activationHook
	all := make([]string, 0, len(r.activated))
	for name := range r.activated {
		all = append(all, name)
	}
	sort.Strings(all)
	r.mu.Unlock()
	if hook != nil && len(names) > 0 {
		hook(all)
	}
	return out, total
}

// ActivatedNames returns the sorted names of externally-sourced tools that the
// model has retrieved. The caller persists them so a resumed session keeps them
// visible without another search_tools round (issue 1101 activation tail).
func (r *Registry) ActivatedNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.activated))
	for name := range r.activated {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// RestoreActivated marks previously retrieved tools as active. Unknown or
// built-in names are ignored so a stale document cannot inject phantom tools.
func (r *Registry) RestoreActivated(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		if _, ok := r.tools[name]; ok && r.sources[name] != "" {
			r.activated[name] = true
		}
	}
}

// SetActivationHook installs a callback fired after new tools are activated.
func (r *Registry) SetActivationHook(h func([]string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.activationHook = h
}

// scoreTool ranks a deferred tool against query terms. Name hits outweigh
// description hits so an exact capability name wins over a chatty description.
func scoreTool(terms []string, name, desc, source string) int {
	if len(terms) == 0 {
		return 0
	}
	ln := strings.ToLower(name)
	ld := strings.ToLower(desc)
	ls := strings.ToLower(source)
	score := 0
	for _, t := range terms {
		switch {
		case ln == t:
			score += 100
		case strings.Contains(ln, t):
			score += 25
		}
		if strings.Contains(ld, t) {
			score += 6
		}
		if strings.Contains(ls, t) {
			score += 3
		}
	}
	return score
}

// deferredCountLocked counts externally-sourced tools that are not activated.
func (r *Registry) deferredCountLocked() int {
	n := 0
	for name, src := range r.sources {
		if src != "" && !r.activated[name] {
			n++
		}
	}
	return n
}

func (r *Registry) foldThreshold() int {
	if r.opts.FoldThreshold == 0 {
		return DefaultFoldThreshold
	}
	return r.opts.FoldThreshold
}

// SetFolding overrides the fold policy after construction. The plugin calls it
// during Init, once [plugins.options."tool.registry"] has been read.
func (r *Registry) SetFolding(threshold int, alwaysVisible []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.FoldThreshold = threshold
	if alwaysVisible != nil {
		r.opts.AlwaysVisible = alwaysVisible
	}
}

// docLocked builds a ToolDoc for one registered tool.
func (r *Registry) docLocked(name string) wfcore.ToolDoc {
	tool := r.tools[name]
	desc := r.descs[name]
	if d, ok := tool.(wfcore.ToolDescriber); ok {
		desc = d.Description()
	}
	if desc == "" {
		desc = schemaDescription(tool.Schema())
	}
	return wfcore.ToolDoc{Name: name, Description: desc, Source: r.sources[name], Schema: tool.Schema()}
}

// schemaDescription reads the schema's top-level description, which is where
// most MCP servers put their one-line summary.
func schemaDescription(raw json.RawMessage) string {
	var head struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return ""
	}
	return head.Description
}
