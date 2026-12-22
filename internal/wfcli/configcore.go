package wfcli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfconfig"
)

// runCoreConfig implements the 0002 config surface: validate, dump, get and
// catalog over the four merged layers.
func runConfigCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return runConfig(args, stdout, stderr)
	}
	switch args[0] {
	case "layers":
		return runCoreConfig(args[1:], stdout, stderr)
	case "catalog", "get":
		return runCoreConfig(args, stdout, stderr)
	case "validate", "dump":
		// Keep the provider-config form when a file is named explicitly.
		for _, a := range args[1:] {
			if a == "--config" || a == "--file" {
				return runConfig(args, stdout, stderr)
			}
		}
		return runCoreConfig(args, stdout, stderr)
	default:
		return runConfig(args, stdout, stderr)
	}
}

func runCoreConfig(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return coreCfgErr(stderr, "usage: wf config validate|dump|get|catalog")
	}
	cmd := args[0]
	file, jsonOut, check, write := "", false, false, false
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
		case args[i] == "--check":
			check = true
		case args[i] == "--write":
			write = true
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
		b, err := wfconfig.CatalogJSON()
		if err != nil {
			fmt.Fprintf(stderr, "wf: config: %v\n", err)
			return 1
		}
		const path = "docs/config-catalog.json"
		switch {
		case write:
			if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
				fmt.Fprintf(stderr, "wf: config: %v\n", err)
				return 1
			}
			return 0
		case check:
			want, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(stderr, "wf: config: read %s: %v\n", path, err)
				return 1
			}
			if strings.TrimSpace(string(want)) != string(b) {
				fmt.Fprintf(stderr, "wf: config: %s is stale; run wf config catalog --write\n", path)
				return 1
			}
			fmt.Fprintln(stdout, "config catalog ok")
			return 0
		default:
			fmt.Fprintln(stdout, string(b))
			return 0
		}
	default:
		return coreCfgErr(stderr, "unknown config command "+cmd)
	}
}

func coreCfgErr(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: config: %s\n", msg)
	return 2
}
