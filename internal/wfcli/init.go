package wfcli

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// initDefaults holds the model, credential env var and optional endpoint for
// the vendors wf can discover without config. No secret value ever appears here.
type initDefaults struct {
	model     string
	apiKeyEnv string
	baseURL   string
}

var initVendorDefaults = map[string]initDefaults{
	"anthropic":  {"claude-sonnet-4-5", "ANTHROPIC_API_KEY", ""},
	"openai":     {"gpt-4o", "OPENAI_API_KEY", ""},
	"deepseek":   {"deepseek-chat", "DEEPSEEK_API_KEY", ""},
	"google":     {"gemini-2.5-pro", "GEMINI_API_KEY", ""},
	"openrouter": {"anthropic/claude-sonnet-4.5", "OPENROUTER_API_KEY", ""},
	"xai":        {"grok-3", "XAI_API_KEY", ""},
	"ollama":     {"qwen2.5-coder", "", "http://127.0.0.1:11434"},
}

// initVendorOrder matches wfprovider.DiscoverFromEnv priority when choosing an
// interactive default from the current environment.
var initVendorOrder = []string{"anthropic", "openai", "deepseek", "google", "openrouter", "xai", "ollama"}

type initProviderTOML struct {
	Kind      string `toml:"kind"`
	Wire      string `toml:"wire"`
	Model     string `toml:"model"`
	BaseURL   string `toml:"base_url,omitempty"`
	APIKeyEnv string `toml:"api_key_env,omitempty"`
}

type initTOML struct {
	Plugins struct {
		Options struct {
			Provider struct {
				GoAI struct {
					DefaultWire  string                      `toml:"default_wire"`
					DefaultModel string                      `toml:"default_model"`
					Providers    map[string]initProviderTOML `toml:"providers"`
				} `toml:"goai"`
			} `toml:"provider"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// runInit implements `wf init`, writing a 0600 config that references an env
// var instead of a plaintext key. The generated TOML is validated with
// wfprovider.LoadProviderConfig before and after it is written.
func runInit(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var provider, model, baseURL, apiKeyEnv, output string
	var force, nonInteractive bool
	fs.StringVar(&provider, "provider", "", "provider kind (openai, anthropic, deepseek, google, openrouter, xai, ollama, ...)")
	fs.StringVar(&model, "model", "", "default model id")
	fs.StringVar(&baseURL, "base-url", "", "custom provider endpoint")
	fs.StringVar(&apiKeyEnv, "api-key-env", "", "env var holding the API key (never a literal key)")
	fs.StringVar(&output, "output", "", "config path (default $WF_HOME/config.toml)")
	fs.BoolVar(&force, "force", false, "overwrite an existing config")
	fs.BoolVar(&nonInteractive, "non-interactive", false, "accept defaults without prompting")
	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: wf init [--provider KIND] [--model ID] [--base-url URL] [--api-key-env ENV] [--output PATH] [--force] [--non-interactive]\n")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "WF1009: wf init: unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	def := initEnvDefaults()
	reader := bufio.NewReader(stdin)
	kind := provider
	if kind == "" && !nonInteractive {
		kind = promptSelectOptions(reader, stdout, "Provider", def.kind, initProviderOptions(def.kind, os.Getenv))
	}
	if kind == "" {
		kind = def.kind
	}
	info, ok := wfprovider.LookupKind(kind)
	if !ok {
		fmt.Fprintf(stderr, "WF2006: unknown provider kind %q (supported: %s)\n", kind, strings.Join(wfprovider.Kinds(), ", "))
		return 1
	}
	d := initVendorDefaults[info.Kind]
	defaults := initSelected{kind: info.Kind, model: d.model, baseURL: d.baseURL, apiKeyEnv: d.apiKeyEnv}
	if info.Kind == def.kind {
		defaults = def
	}
	m := model
	if m == "" && !nonInteractive {
		choices := initModelChoices(info.Kind, defaults)
		if len(choices) == 0 {
			fmt.Fprintf(stdout, "Model (custom ID for %s, blank = none):\n", info.Kind)
			m = promptLine(reader, stdout, "Model", "")
		} else {
			m = promptSelect(reader, stdout, "Model", choices[0], choices)
		}
	}
	if m == "" {
		m = defaults.model
	}
	if m == "" {
		fmt.Fprintf(stderr, "WF1009: provider %q needs --model (no default model known)\n", info.Kind)
		return 1
	}
	u := baseURL
	if u == "" && !nonInteractive {
		u = promptLine(reader, stdout, "Base URL (optional)", defaults.baseURL)
	}
	if u == "" {
		u = defaults.baseURL
	}
	env := apiKeyEnv
	if env == "" && !nonInteractive {
		env = promptLine(reader, stdout, "API key env var (never paste a secret)", defaults.apiKeyEnv)
	}
	if env == "" {
		env = defaults.apiKeyEnv
	}
	if env != "" && !validEnvName(env) {
		fmt.Fprintf(stderr, "WF1009: invalid --api-key-env %q (expected an env var name, never a secret)\n", env)
		return 1
	}

	path := output
	if path == "" {
		path = defaultInitConfigPath()
	}
	body, err := renderInitTOML(info.Kind, string(info.DefaultWire), m, u, env)
	if err != nil {
		fmt.Fprintf(stderr, "WF1009: wf init: %v\n", err)
		return 1
	}
	written, err := writeInitConfig(path, body, force)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s (provider=%s model=%s api_key_env=%s)\n",
		written, info.Kind, m, env)
	if env != "" && os.Getenv(env) == "" {
		fmt.Fprintf(stdout, "set %s before running wf\n", env)
	}
	return 0
}

type initSelected struct {
	kind, model, baseURL, apiKeyEnv string
}

func initEnvDefaults() initSelected {
	discovered := wfprovider.DiscoverFromEnv(os.Getenv)
	if discovered != nil {
		for _, kind := range initVendorOrder {
			if spec, ok := discovered.Providers[kind]; ok {
				return initSelected{
					kind: spec.Kind, model: spec.Model,
					baseURL: spec.BaseURL, apiKeyEnv: spec.APIKeyEnv,
				}
			}
		}
	}
	d := initVendorDefaults["openai"]
	return initSelected{kind: "openai", model: d.model, apiKeyEnv: d.apiKeyEnv, baseURL: d.baseURL}
}

func promptLine(reader *bufio.Reader, stdout io.Writer, label, def string) string {
	fmt.Fprintf(stdout, "%s [%s]: ", label, def)
	if reader == nil {
		return def
	}
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return def
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func validEnvName(s string) bool {
	if s == "" {
		return true
	}
	for i, r := range s {
		letter := r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
		digit := r >= '0' && r <= '9'
		if i == 0 && !letter {
			return false
		}
		if !letter && !digit {
			return false
		}
	}
	return true
}

func defaultInitConfigPath() string {
	base := os.Getenv("WF_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			base = ".wonderful"
		} else {
			base = filepath.Join(home, ".wonderful")
		}
	}
	return filepath.Join(base, "config.toml")
}

func renderInitTOML(kind string, wire, model, baseURL, apiKeyEnv string) ([]byte, error) {
	var doc initTOML
	doc.Plugins.Options.Provider.GoAI.DefaultWire = string(wire)
	doc.Plugins.Options.Provider.GoAI.DefaultModel = model
	doc.Plugins.Options.Provider.GoAI.Providers = map[string]initProviderTOML{
		kind: {
			Kind: kind, Wire: string(wire), Model: model,
			BaseURL: baseURL, APIKeyEnv: apiKeyEnv,
		},
	}
	return toml.Marshal(doc)
}

func writeInitConfig(path string, body []byte, force bool) (string, error) {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return "", &wfcore.WFError{Code: wfcore.WF1009, Op: "init_overwrite",
				Msg:  "config already exists: " + path,
				Hint: "pass --force to overwrite"}
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".wf-init-*.toml")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	// Validate before promoting the temp file into place.
	if _, err := wfprovider.LoadProviderConfig(name); err != nil {
		return "", err
	}
	if err := os.Rename(name, path); err != nil {
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	// Validate the final path too, so callers can rely on LoadProviderConfig.
	if _, err := wfprovider.LoadProviderConfig(path); err != nil {
		return "", err
	}
	return path, nil
}
