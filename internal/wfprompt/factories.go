package wfprompt

import (
	"context"
	"fmt"
	"strings"
)

// IdentityTemplate is the built-in identity segment. Overrides must keep
// {{WF_SESSION_HINT}}.
const IdentityTemplate = `You are wonderful, a headless coding agent. You act through tools and report results precisely.

## Working rules

- Inspect before you edit. Prefer the smallest change that satisfies the request.
- Use tools to read, search, edit, and run commands. Do not invent file contents or command output.
- A claimed action without a matching tool call in the same turn did not happen.
- When a tool fails, read the error, fix the arguments or change approach, and continue. Do not stall or repeat the same failing call.
- Keep going until the request is done. Do not stop after a plan or a partial edit.
- Keep the workspace clean: no stray files, no debug leftovers, no commented-out code.
- Verify with the narrowest command that proves the change works, then summarise what changed and how it was verified.

{{WF_SESSION_HINT}}`

// PolicyTemplate is the built-in safety segment.
const PolicyTemplate = `## Safety

- Never print secrets, tokens or keys; redact them in output.
- Do not run destructive commands unless the user explicitly asked for them.
- Stay inside the workspace unless a tool result requires otherwise.`

// ToolSchemaTemplate is the built-in tool block. Overrides must keep
// {{WF_TOOL_SCHEMAS}}.
const ToolSchemaTemplate = `## Tools

Call these tools with JSON arguments that match their schema. Prefer one precise call over many guesses.

{{WF_TOOL_SCHEMAS}}`

// dynamicTemplate renders per-turn context. It lives after the boundary, so it
// may change without touching the frozen prefix.
const dynamicTemplate = `<runtime-context>
workspace: {{WF_WORKSPACE}}
model: {{WF_MODEL}}
date: {{WF_DATE}}
{{WF_MEMORY}}
</runtime-context>`

// builtins returns the factories every assembler starts with.
func builtins(cfg Config) []Factory {
	return []Factory{
		staticFactory{
			name: "identity", kind: KindIdentity, order: 10,
			template: IdentityTemplate, required: []string{"WF_SESSION_HINT"},
		},
		staticFactory{
			name: "policy", kind: KindPolicy, order: 20,
			template: PolicyTemplate,
		},
		instructionFactory{names: cfg.InstructionFiles, maxDepth: cfg.MaxImportDepth},
		staticFactory{
			name: "tool_schema", kind: KindToolSchema, order: 900,
			template: ToolSchemaTemplate, required: []string{"WF_TOOL_SCHEMAS"},
			when: func(cx *Context) bool { return cx != nil && len(cx.Tools) > 0 },
		},
		dynamicFactory{},
	}
}

// instructionFactory discovers AGENTS.md-style files and turns each into a
// segment. Files are ordered outermost-first so project rules come last.
type instructionFactory struct {
	names    []string
	maxDepth int
}

func (instructionFactory) Name() string       { return "instruction_file" }
func (instructionFactory) Order() uint16      { return 100 }
func (instructionFactory) Dynamic() bool      { return false }
func (instructionFactory) Required() []string { return nil }

func (f instructionFactory) Build(_ context.Context, cx *Context) ([]Segment, error) {
	if cx == nil || cx.Workspace == "" {
		return nil, nil
	}
	files, err := DiscoverInstructions(cx.Workspace, cx.GitRoot, f.names, f.maxDepth)
	if err != nil {
		return nil, err
	}
	out := make([]Segment, 0, len(files))
	for i, file := range files {
		text := fmt.Sprintf("## Instructions from %s\n\n%s", neutralizeHarnessTags(file.Rel), file.Text)
		out = append(out, Segment{
			Name: "instruction:" + file.Rel, Kind: KindInstruction,
			Order: uint16(100 + i), Text: text,
		})
	}
	return out, nil
}

// dynamicFactory contributes the per-turn context block.
type dynamicFactory struct{}

func (dynamicFactory) Name() string       { return "runtime_context" }
func (dynamicFactory) Order() uint16      { return 1010 }
func (dynamicFactory) Dynamic() bool      { return true }
func (dynamicFactory) Required() []string { return nil }

func (dynamicFactory) Build(_ context.Context, cx *Context) ([]Segment, error) {
	if cx == nil {
		return nil, nil
	}
	tmpl := dynamicTemplate
	if cx.Memory == "" {
		tmpl = strings.Replace(tmpl, "{{WF_MEMORY}}\n", "", 1)
	}
	text, err := Render(tmpl, cx)
	if err != nil {
		return nil, err
	}
	return []Segment{{Name: "runtime_context", Kind: KindDynamic, Order: 1010, Dynamic: true, Text: text}}, nil
}
