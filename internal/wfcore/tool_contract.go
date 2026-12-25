package wfcore

import "encoding/json"

// ToolDoc is the model-facing description of one registered tool.
type ToolDoc struct {
	Name string
	// Description is the tool's model-facing summary. It is short by design:
	// the full contract stays in Schema.
	Description string
	// Source is the plugin that injected the tool. Empty means built in;
	// "mcp:<server>" marks an externally-sourced tool, which is what the
	// registry folds behind search_tools once the count grows past the
	// threshold (issue 1101 D1).
	Source string
	Schema json.RawMessage
}

// ToolDescriber is the optional interface a Tool implements to expose a
// model-facing summary. Tools without it fall back to their schema's
// top-level "description" property.
type ToolDescriber interface {
	Description() string
}

// ToolSourceRegistrar is the optional registry extension that records which
// plugin injected a tool. Registries that implement it can fold externally
// sourced tools behind search_tools (issue 1101 D1); a registry without it just
// ignores provenance.
type ToolSourceRegistrar interface {
	RegisterFrom(source, name string, tool Tool) error
}
