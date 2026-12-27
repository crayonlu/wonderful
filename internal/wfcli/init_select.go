package wfcli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/crayonlu/wonderful/internal/wfprovider"
)

type selectOption struct {
	value   string
	display string
}

// initProviderOptions puts the seven zero-config vendors first, followed by
// every remaining canonical kind from wfprovider.Kinds(). Vendors whose
// credential env is already present are flagged so the user can spot them.
func initProviderOptions(def string, getenv func(string) string) []selectOption {
	if getenv == nil {
		getenv = os.Getenv
	}
	seen := make(map[string]bool, len(initVendorOrder))
	opts := make([]selectOption, 0, len(initVendorOrder)+len(wfprovider.Kinds()))
	add := func(kind string) {
		if seen[kind] {
			return
		}
		seen[kind] = true
		display := kind
		if initEnvDetected(kind, getenv) {
			display += " [detected]"
		}
		if kind == def {
			display += " (default)"
		}
		opts = append(opts, selectOption{value: kind, display: display})
	}
	for _, kind := range initVendorOrder {
		add(kind)
	}
	for _, kind := range wfprovider.Kinds() {
		add(kind)
	}
	return opts
}

func initEnvKeys(kind string) []string {
	switch kind {
	case "ollama":
		return []string{"OLLAMA_HOST"}
	case "google":
		return []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}
	}
	if env := initVendorDefaults[kind].apiKeyEnv; env != "" {
		return []string{env}
	}
	return nil
}

func initEnvDetected(kind string, getenv func(string) string) bool {
	for _, key := range initEnvKeys(kind) {
		if getenv(key) != "" {
			return true
		}
	}
	return false
}

// initModelChoices lists the discovered default (when selecting the default
// kind) and the vendor's known default model, without duplicates.
func initModelChoices(kind string, def initSelected) []string {
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	if def.kind == kind {
		add(def.model)
	}
	add(initVendorDefaults[kind].model)
	return out
}

// promptSelect prints a numbered list and reads one selection. Empty input
// returns def; a 1-based number selects items[i-1]; anything else is returned
// verbatim so callers can still accept a kind name or a custom model ID.
func promptSelect(reader *bufio.Reader, stdout io.Writer, label, def string, items []string) string {
	opts := make([]selectOption, len(items))
	for i, item := range items {
		opts[i] = selectOption{value: item, display: item}
	}
	return promptSelectOptions(reader, stdout, label, def, opts)
}

// promptSelectOptions prints a numbered list followed by a number prompt. The
// visible input asks for a 1-based index, never a name, while blank input still
// accepts the default and a name remains a valid fallback entry.
func promptSelectOptions(reader *bufio.Reader, stdout io.Writer, label, def string, opts []selectOption) string {
	defaultNum := 1
	for i, opt := range opts {
		if opt.value == def {
			defaultNum = i + 1
			break
		}
	}
	fmt.Fprintf(stdout, "%s:\n", label)
	for i, opt := range opts {
		fmt.Fprintf(stdout, "  %d) %s\n", i+1, opt.display)
	}
	choice := promptLine(reader, stdout, "Select number", strconv.Itoa(defaultNum))
	if n, err := strconv.Atoi(choice); err == nil && n >= 1 && n <= len(opts) {
		return opts[n-1].value
	}
	return choice
}
