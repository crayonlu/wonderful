package wfcore

import "sort"

// presetTable is the compiled, built-in set of plugin-id lists. Preset expansion is
// deliberately data, not config resolution code (issue 0002 builds on this).
// A preset may name plugins that this binary does not build in: those are "known but
// unavailable" (WF1005), not "unknown" (WF1001).
var presetTable = map[string][]PluginID{
	"minimal": {"core.registry"},
	"coding": {
		"core.registry", "engine.default", "provider.goai", "tool.shell", "tool.fs",
		"context.four-layer", "session.jsonl", "memory.markdown-fts", "approval.policy",
		"sandbox.default", "hooks.claude-compat", "credentials.file", "tool.codemode",
	},
	"ci": {
		"core.registry", "engine.default", "provider.goai", "tool.shell",
		"session.jsonl", "approval.policy", "credentials.file",
	},
	// headless is the set `wf run` boots: one turn engine, one provider, the
	// durable session, and the built-in coding tools. No UI plugins.
	"headless": {
		"core.registry", "core.control", "engine.default", "provider.goai", "session.sqlite",
		"credentials.file", "redact.default", "context.compact", "context.tokens", "context.prompt", "skills.md", "attach.image",
		"rewind.shadowgit", "tool.registry", "tool.fs",
		"tool.search", "tool.shell", "tool.todo", "tool.ask", "tool.output", "tool.web", "tool.codemode",
		"memory.markdown-fts", "memory.search",
	},
	"sdk": {
		"core.registry", "engine.default", "provider.goai", "session.jsonl",
		"interop.headless", "interop.acp-sdk", "credentials.file",
	},
}

// PresetNames returns the sorted names of the compiled presets.
func PresetNames() []string {
	names := make([]string, 0, len(presetTable))
	for n := range presetTable {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// PresetPlugins returns a defensive copy of one preset's plugin ids.
func PresetPlugins(name string) ([]PluginID, bool) {
	ids, ok := presetPlugins(name)
	if !ok {
		return nil, false
	}
	return append([]PluginID(nil), ids...), true
}

// presetPlugins returns the ids for a preset (nil if it does not exist).
func presetPlugins(name string) ([]PluginID, bool) {
	ids, ok := presetTable[name]
	return ids, ok
}

// knownCatalog reports whether id is a compiled-known plugin id (it may still be
// not built in this binary). Preset entries count as known.
func knownCatalog(id PluginID) bool {
	for _, ids := range presetTable {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
	}
	return false
}
