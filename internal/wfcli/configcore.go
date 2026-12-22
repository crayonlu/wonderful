package wfcli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// runCoreConfig implements the 0002 config surface: validate, dump, get and
// catalog over the four merged layers.
func runConfigCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "layers" {
		return runCoreConfig(args[1:], stdout, stderr)
	}
	return runConfig(args, stdout, stderr)
}

func runCoreConfig(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return coreCfgErr(stderr, "usage: wf config validate|dump|get|catalog")
	}
	cmd := args[0]
	file, jsonOut := "", false
	var words []string
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--file" && i+1 < len(args):
			file = args[i+1]
			i++
		case args[i] == "--config" && i+1 < len(args):
			file = args[i+1]
			i++
		case args[i] == "--json":
			jsonOut = true
		default:
			words = append(words, args[i])
		}
	}
	opts := wfconfig.DefaultOptions()
	if file != "" {
		opts.UserFile = file
		opts.SkipManaged = true
		opts.TrustProject = false
	}
	switch cmd {
	case "validate":
		cfg, err := wfconfig.Load(opts)
		if err == nil {
			err = wfconfig.Validate(cfg)
		}
		if err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{"ok": true, "sources": cfg.Sources, "preset": cfg.Preset})
		} else {
			fmt.Fprintln(stdout, "config ok")
		}
		return 0
	case "dump":
		cfg, err := wfconfig.Load(opts)
		if err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		if err := wfconfig.Validate(cfg); err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		b, err := wfconfig.Dump(cfg)
		if err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(b))
		return 0
	case "get":
		if len(words) == 0 {
			return coreCfgErr(stderr, "usage: wf config get <dotted.key>")
		}
		cfg, err := wfconfig.Load(opts)
		if err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		key := words[0]
		v, ok := wfconfig.Lookup(cfg, key)
		if !ok {
			fmt.Fprintf(stderr, "wf: config: %s is not set\n", key)
			return 1
		}
		prov := cfg.Provenance[key]
		if jsonOut {
			writeJSON(stdout, map[string]any{"key": key, "value": v, "source": prov})
		} else {
			fmt.Fprintf(stdout, "%v (source=%s)\n", v, prov.Source)
		}
		return 0
	case "catalog":
		type entry struct {
			ID       string   `json:"id"`
			Kind     string   `json:"kind"`
			Features []string `json:"features,omitempty"`
		}
		var out []entry
		for _, m := range wfcore.RegisteredMeta() {
			out = append(out, entry{ID: string(m.ID), Kind: string(m.Kind), Features: m.Features.Names()})
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"plugins": out}); err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		return 0
	default:
		return coreCfgErr(stderr, "unknown config command "+cmd)
	}
}

func coreCfgErr(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: config: %s\n", msg)
	return 2
}
