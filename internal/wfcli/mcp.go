// Package wfcli: `wf mcp` inspects and authorizes configured MCP servers.
package wfcli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// runMcp implements `wf mcp list` (BF-0603-INSPECT) and `wf mcp auth`
// (BF-0604-CLI).
func runMcp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: wf mcp list|auth <server>")
		return 2
	}
	switch args[0] {
	case "list":
		return runMcpList(args[1:], stdout, stderr)
	case "auth":
		return runMcpAuth(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "wf: mcp: unknown command %q\n", args[0])
		return 2
	}
}

// mcpListRow is one server's listing, exported for --json.
type mcpListRow struct {
	Server   string   `json:"server"`
	Protocol string   `json:"protocol,omitempty"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason,omitempty"`
	Tools    []string `json:"tools,omitempty"`
}

// runMcpList connects every configured server one at a time, prints its
// protocol version and real (un-namespaced) tool names, and disconnects. A
// server that fails to connect is reported inline rather than aborting the
// whole listing (BF-0603-INSPECT: this was previously only visible in the
// McpServerReady/McpServerFailed capability events).
func runMcpList(args []string, stdout, stderr io.Writer) int {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}
	cfg, err := wfmcp.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		fmt.Fprintf(stderr, "wf: mcp: %v\n", err)
		return 1
	}
	cfg.Store, cfg.OAuth = mcpCredentialStore(stderr)
	if len(cfg.Servers) == 0 {
		fmt.Fprintln(stdout, "no MCP servers configured")
		return 0
	}
	names := make([]string, 0, len(cfg.Servers))
	bySpec := map[string]wfmcp.ServerSpec{}
	for _, s := range cfg.Servers {
		names = append(names, s.Name)
		bySpec[s.Name] = s
	}
	sort.Strings(names)
	var rows []mcpListRow
	for _, name := range names {
		spec := bySpec[name]
		one := wfmcp.PoolConfig{Settings: cfg.Settings, Servers: []wfmcp.ServerSpec{spec}, Store: cfg.Store, OAuth: cfg.OAuth}
		pool, perr := wfmcp.NewPool(one, nil)
		if perr != nil {
			rows = append(rows, mcpListRow{Server: name, Status: "error", Reason: perr.Error()})
			continue
		}
		servers := pool.Servers()
		if len(servers) == 0 {
			rows = append(rows, mcpListRow{Server: name, Status: "unreachable", Reason: "connect failed"})
			_ = pool.Close()
			continue
		}
		hand := servers[0].Handshake()
		var toolNames []string
		for _, t := range pool.Tools() {
			toolNames = append(toolNames, t.OriginalName)
		}
		sort.Strings(toolNames)
		r := mcpListRow{Server: name, Status: "ok", Tools: toolNames}
		if hand != nil {
			r.Protocol = hand.ProtocolVersion
		}
		rows = append(rows, r)
		_ = pool.Close()
	}
	if jsonOut {
		writeJSON(stdout, rows)
		return 0
	}
	for _, r := range rows {
		if r.Status != "ok" {
			fmt.Fprintf(stdout, "%s: %s (%s)\n", r.Server, r.Status, r.Reason)
			continue
		}
		fmt.Fprintf(stdout, "%s: protocol=%s tools=%d\n", r.Server, r.Protocol, len(r.Tools))
		for _, t := range r.Tools {
			fmt.Fprintf(stdout, "  - %s\n", t)
		}
	}
	return 0
}

// runMcpAuth drives the OAuth 2.1 flow for one configured server from a
// standalone terminal, instead of requiring it to happen inside `wf run`
// (BF-0604-CLI). It prints the full authorization URL (the headless hook) and
// reads the pasted code from stdin, then forces one token fetch so the
// refresh/access token pair lands in the credential store before `wf run`
// ever touches the server.
func runMcpAuth(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: wf mcp auth <server>")
		return 2
	}
	name := args[0]
	cfg, err := wfmcp.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		fmt.Fprintf(stderr, "wf: mcp: %v\n", err)
		return 1
	}
	var spec wfmcp.ServerSpec
	found := false
	for _, s := range cfg.Servers {
		if s.Name == name {
			spec, found = s, true
			break
		}
	}
	if !found {
		fmt.Fprintf(stderr, "wf: mcp: no server named %q\n", name)
		return 2
	}
	if spec.OAuthCredential == "" {
		fmt.Fprintf(stderr, "wf: mcp: %s does not use oauth (set oauth_credential in its config)\n", name)
		return 2
	}
	store, _ := mcpCredentialStore(stderr)
	if store == nil {
		fmt.Fprintln(stderr, "wf: mcp: enable credentials.file to use oauth")
		return 1
	}
	hooks := wfmcp.OAuthHooks{
		OpenURL: func(url string) error {
			fmt.Fprintf(stdout, "open this URL to authorize %s:\n%s\n", name, url)
			return nil
		},
		ReadCode: func(_ context.Context, authURL string) (string, error) {
			fmt.Fprintf(stdout, "open this URL to authorize %s:\n%s\n", name, authURL)
			fmt.Fprint(stdout, "paste the code (or full redirect URL): ")
			line, _, rerr := bufio.NewReader(Stdin).ReadLine()
			if rerr != nil {
				return "", rerr
			}
			return string(line), nil
		},
	}
	transport, err := spec.SpecWithStore(store, hooks)
	if err != nil {
		fmt.Fprintf(stderr, "wf: mcp: %v\n", err)
		return 1
	}
	if transport.Auth == nil {
		fmt.Fprintln(stderr, "wf: mcp: no auth configured for this server")
		return 1
	}
	if _, err := transport.Auth(context.Background()); err != nil {
		fmt.Fprintf(stderr, "wf: mcp: authorization failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s authorized\n", name)
	return 0
}

// mcpCredentialStore opens the configured credential store for OAuth token
// persistence. A missing/disabled store returns (nil, hooks) rather than an
// error: `wf mcp list` still lists non-oauth servers, and `wf mcp auth`
// reports the specific problem itself.
func mcpCredentialStore(stderr io.Writer) (wfcore.CredentialStore, wfmcp.OAuthHooks) {
	hooks := wfmcp.DefaultOAuthHooks()
	settings, err := wfcredentials.LoadSettings()
	if err != nil {
		return nil, hooks
	}
	store, err := wfcredentials.OpenFileStoreWith(wfcredentials.Options{
		Path: settings.Path, EnvFallback: settings.EnvFallback,
	})
	if err != nil {
		return nil, hooks
	}
	return store, hooks
}
