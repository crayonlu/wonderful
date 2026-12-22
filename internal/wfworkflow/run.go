package wfworkflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// Status is one node's lifecycle state.
type Status string

const (
	StatusPending Status = "pending"
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)

// Verdict is a verifier's structured answer.
type Verdict struct {
	Pass     bool     `json:"pass"`
	Gaps     []string `json:"gaps,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
}

// NodeState is the durable result of one node.
type NodeState struct {
	Status  Status   `json:"status"`
	Output  string   `json:"output,omitempty"`
	Digest  string   `json:"digest,omitempty"`
	Verdict *Verdict `json:"verdict,omitempty"`
}

// State is the atomic workflow journal.
type State struct {
	GraphHash string               `json:"graph_hash"`
	Def       Def                  `json:"def"`
	Nodes     map[NodeID]NodeState `json:"nodes"`
}

// Outcome is what a completed run reports.
type Outcome struct {
	Passed bool
	State  *State
}

// Agent runs one workflow node. The runner is responsible for honoring the
// read-only kind; verifier nodes are always passed wfsubagent.KindExplore.
type Agent func(ctx context.Context, kind wfsubagent.Kind, name, prompt string) (string, error)

// Options configures the engine.
type Options struct {
	MaxLayerWidth int
	// StateDir holds one <name>.json per workflow; empty disables persistence.
	StateDir string
}

func (o Options) withDefaults() Options {
	if o.MaxLayerWidth <= 0 {
		o.MaxLayerWidth = 16
	}
	return o
}

// Engine executes DAG definitions.
type Engine struct {
	opts Options
}

// New builds an engine.
func New(opts Options) *Engine { return &Engine{opts: opts.withDefaults()} }

// Validate is the package-level validation entry point.
func (e *Engine) Validate(def Def) (*Topology, error) { return Validate(def) }

// Run executes the DAG layer by layer. Completed nodes in an existing state
// file are skipped when the graph hash matches.
func (e *Engine) Run(ctx context.Context, def Def, agent Agent) (*Outcome, error) {
	path := e.pathFor(def)
	st, err := e.loadOrNew(def, path)
	if err != nil {
		return nil, err
	}
	return e.run(ctx, def, st, agent, path)
}

// StatePath returns the state file for def ("" when persistence is off).
func (e *Engine) StatePath(def Def) string { return e.pathFor(def) }

// Resume reloads a state file and continues it.
func (e *Engine) Resume(ctx context.Context, path string, def Def, agent Agent) (*Outcome, error) {
	st, err := loadState(path)
	if err != nil {
		return nil, err
	}
	want := GraphHash(def)
	if st.GraphHash != want {
		return nil, defErr(wfcore.WF5204,
			"workflow graph changed since the state was written")
	}
	return e.run(ctx, def, st, agent, path)
}

func (e *Engine) loadOrNew(def Def, path string) (*State, error) {
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			st, err := loadState(path)
			if err != nil {
				return nil, err
			}
			if st.GraphHash != GraphHash(def) {
				return nil, defErr(wfcore.WF5204,
					"workflow graph changed since the state was written")
			}
			return st, nil
		}
	}
	return &State{GraphHash: GraphHash(def), Def: def, Nodes: map[NodeID]NodeState{}}, nil
}

func (e *Engine) run(ctx context.Context, def Def, st *State, agent Agent, path string) (*Outcome, error) {
	topo, err := Validate(def)
	if err != nil {
		return nil, err
	}
	byID := make(map[NodeID]Node, len(def.Nodes))
	for _, n := range def.Nodes {
		byID[n.ID] = n
	}
	passed := true
	for _, layer := range topo.Layers {
		var mu sync.Mutex
		// Snapshot the board under the same lock the writers use; the fan-out
		// loop must not touch st.Nodes while goroutines write to it.
		mu.Lock()
		snap := make(map[NodeID]NodeState, len(st.Nodes))
		for k, v := range st.Nodes {
			snap[k] = v
		}
		mu.Unlock()
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(e.opts.MaxLayerWidth)
		for _, id := range layer {
			id := id
			node := byID[id]
			// Snapshot inputs before fan-out: same-layer nodes cannot depend on
			// each other, so these reads are stable and race-free.
			prompt := buildPrompt(node, snap)
			var parts []string
			if node.Kind == NodeAggregate {
				for _, r := range node.Reads {
					parts = append(parts, string(r)+":\n"+snap[r].Output)
				}
			}
			if snap[id].Status == StatusDone {
				continue
			}
			g.Go(func() error {
				out, vs, err := e.runNode(gctx, node, prompt, parts, agent)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					st.Nodes[id] = NodeState{Status: StatusFailed}
					if code := wfcore.CodeOf(err); code == wfcore.WF5205 || code == wfcore.WF5204 {
						return err
					}
					return defErr(wfcore.WF5206, "node "+string(id)+" failed: "+err.Error())
				}
				st.Nodes[id] = NodeState{Status: StatusDone, Output: out, Digest: digest(out), Verdict: vs}
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			_ = e.save(st, path)
			if wfcore.CodeOf(err) == wfcore.WF5205 {
				return &Outcome{Passed: false, State: st}, err
			}
			return nil, err
		}
		if err := e.save(st, path); err != nil {
			return nil, err
		}
	}
	for _, n := range def.Nodes {
		ns := st.Nodes[n.ID]
		if ns.Status != StatusDone {
			passed = false
		}
		if ns.Verdict != nil && !ns.Verdict.Pass {
			passed = false
		}
	}
	return &Outcome{Passed: passed, State: st}, nil
}

func (e *Engine) runNode(ctx context.Context, n Node, prompt string, parts []string, agent Agent) (string, *Verdict, error) {
	switch n.Kind {
	case NodeAggregate:
		return strings.Join(parts, "\n\n"), nil, nil
	case NodeVerifier:
		out, err := agent(ctx, wfsubagent.KindExplore, string(n.ID), prompt)
		if err != nil {
			return "", nil, err
		}
		v, err := parseVerdict(out)
		if err != nil {
			return "", nil, err
		}
		return out, v, nil
	default:
		kind := n.AgentKind
		if kind == "" {
			kind = wfsubagent.KindGeneral
		}
		out, err := agent(ctx, kind, string(n.ID), prompt)
		if err != nil {
			return "", nil, err
		}
		return out, nil, nil
	}
}

func buildPrompt(n Node, nodes map[NodeID]NodeState) string {
	var b strings.Builder
	b.WriteString(n.Prompt)
	for _, r := range n.Reads {
		b.WriteString("\n\n## ")
		b.WriteString(string(r))
		b.WriteString("\n")
		b.WriteString(nodes[r].Output)
	}
	return b.String()
}

// parseVerdict requires a JSON object with an explicit pass boolean. Anything
// else is fail-closed WF5205; a missing verdict never counts as pass.
func parseVerdict(out string) (*Verdict, error) {
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		return nil, defErr(wfcore.WF5205, "verifier returned no verdict")
	}
	var wire struct {
		Pass     *bool    `json:"pass"`
		Gaps     []string `json:"gaps"`
		Evidence []string `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(out[start:end+1]), &wire); err != nil {
		return nil, defErr(wfcore.WF5205, "verifier verdict is not valid JSON: "+err.Error())
	}
	if wire.Pass == nil {
		return nil, defErr(wfcore.WF5205, "verifier verdict has no pass field")
	}
	return &Verdict{Pass: *wire.Pass, Gaps: wire.Gaps, Evidence: wire.Evidence}, nil
}

func (e *Engine) save(st *State, path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// pathFor returns the state file for def, or "" when persistence is off.
func (e *Engine) pathFor(def Def) string {
	if e.opts.StateDir == "" {
		return ""
	}
	slug := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, def.Name)
	return filepath.Join(e.opts.StateDir, slug+".json")
}

func loadState(path string) (*State, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, defErr(wfcore.WF5204, "workflow state is unreadable: "+err.Error())
	}
	if st.Nodes == nil {
		st.Nodes = map[NodeID]NodeState{}
	}
	return &st, nil
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// SortedIDs returns node ids in a deterministic order (tests/CLI).
func SortedIDs(st *State) []string {
	out := make([]string, 0, len(st.Nodes))
	for id := range st.Nodes {
		out = append(out, string(id))
	}
	sort.Strings(out)
	return out
}
