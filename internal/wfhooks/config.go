package wfhooks

import (
	"encoding/json"
	"os"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// DefaultTimeoutMS is used when a hook does not set one.
const DefaultTimeoutMS = 60_000

// Hook is one configured command hook.
type Hook struct {
	Event     EventName `json:"event" toml:"-"`
	Matcher   string    `json:"matcher,omitempty" toml:"matcher"`
	Command   string    `json:"command" toml:"command"`
	TimeoutMS int       `json:"timeout_ms,omitempty" toml:"timeout_ms"`
	Source    string    `json:"-" toml:"-"`
}

// ID is a stable label for telemetry; it never contains the command's output.
func (h Hook) ID() string { return string(h.Event) + ":" + h.Matcher + ":" + h.Command }

func (h Hook) timeoutMS() int {
	if h.TimeoutMS > 0 {
		return h.TimeoutMS
	}
	return DefaultTimeoutMS
}

// LoadJSON reads a Claude-style settings file:
//
//	{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "..."}]}]}}
//
// A flat entry (matcher + command without the inner list) is accepted too.
func LoadJSON(path string) ([]Hook, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var root struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(b, &root); err != nil {
		return nil, nil, &wfcore.WFError{Code: wfcore.WF6400, Op: "hook_config",
			Msg: "parse " + path + ": invalid JSON", Hint: "check the hooks block"}
	}
	return decodeHookMap(root.Hooks, path, decodeJSONEntry)
}

// LoadTOML reads the wonderful form:
//
//	[[hooks.PreToolUse]]
//	matcher = "Bash"
//	command = "bin/check.sh"
func LoadTOML(path string) ([]Hook, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var root struct {
		Hooks map[string][]map[string]any `toml:"hooks"`
	}
	if err := toml.Unmarshal(b, &root); err != nil {
		return nil, nil, &wfcore.WFError{Code: wfcore.WF6400, Op: "hook_config",
			Msg: "parse " + path + ": invalid TOML", Hint: "check the [[hooks.<Event>]] tables"}
	}
	raw := make(map[string][]json.RawMessage, len(root.Hooks))
	for name, entries := range root.Hooks {
		for _, e := range entries {
			b, err := json.Marshal(e)
			if err != nil {
				return nil, nil, err
			}
			raw[name] = append(raw[name], b)
		}
	}
	return decodeHookMap(raw, path, decodeJSONEntry)
}

// decodeHookMap returns the accepted hooks and the names of events this build
// does not know. An unknown event is a warning, never a failure: Claude's set
// grows between releases, and one new name must not disable every hook.
func decodeHookMap(raw map[string][]json.RawMessage, source string,
	decode func([]byte) (Hook, error)) ([]Hook, []string, error) {
	names := make([]string, 0, len(raw))
	for n := range raw {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []Hook
	var skipped []string
	for _, name := range names {
		event, ok := ParseEvent(name)
		if !ok {
			skipped = append(skipped, name)
			continue
		}
		for _, entry := range raw[name] {
			h, err := decode(entry)
			if err != nil {
				return nil, skipped, err
			}
			h.Event = event
			h.Source = source
			if h.Command == "" {
				return nil, skipped, &wfcore.WFError{Code: wfcore.WF6400, Op: "hook_config",
					Msg: "hook for " + name + " has no command"}
			}
			out = append(out, h)
		}
	}
	return out, skipped, nil
}

// decodeJSONEntry accepts both the nested Claude shape and a flat entry.
func decodeJSONEntry(b []byte) (Hook, error) {
	var nested struct {
		Matcher   string `json:"matcher"`
		Command   string `json:"command"`
		Timeout   int    `json:"timeout"`
		TimeoutMS int    `json:"timeout_ms"`
		Hooks     []struct {
			Type      string `json:"type"`
			Command   string `json:"command"`
			Timeout   int    `json:"timeout"`
			TimeoutMS int    `json:"timeout_ms"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &nested); err != nil {
		return Hook{}, &wfcore.WFError{Code: wfcore.WF6400, Op: "hook_config",
			Msg: "hook entry is not an object"}
	}
	h := Hook{Matcher: nested.Matcher, Command: nested.Command,
		TimeoutMS: firstPositive(nested.TimeoutMS, nested.Timeout)}
	if h.Command == "" && len(nested.Hooks) > 0 {
		// Claude allows several commands under one matcher; the first is the
		// blocking gate, the rest still run in order.
		first := nested.Hooks[0]
		h.Command = first.Command
		h.TimeoutMS = firstPositive(first.TimeoutMS, first.Timeout)
	}
	return h, nil
}

func firstPositive(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// LoadSources merges hook files in order. Missing files are skipped; a present
// but unreadable file is an error so a broken hook config is visible.
func LoadSources(paths ...string) ([]Hook, []string, error) {
	var out []Hook
	var skipped []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		var hooks []Hook
		var skip []string
		var err error
		switch {
		case strings.HasSuffix(p, ".json"):
			hooks, skip, err = LoadJSON(p)
		default:
			hooks, skip, err = LoadTOML(p)
		}
		if err != nil {
			return nil, skipped, err
		}
		out = append(out, hooks...)
		skipped = append(skipped, skip...)
	}
	return out, skipped, nil
}
