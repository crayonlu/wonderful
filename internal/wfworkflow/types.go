// Package wfworkflow implements workflow.dag (issue 0402): a restricted-AST
// DAG with layered fan-out, read-only verifier nodes, atomic state and
// hash-guarded resume. There is no script interpreter and no eval entry point.
package wfworkflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// NodeID is a workflow-local node identifier.
type NodeID string

// NodeKind is the closed set of node kinds.
type NodeKind string

const (
	NodeAgent     NodeKind = "agent"
	NodeVerifier  NodeKind = "verifier"
	NodeAggregate NodeKind = "aggregate"
)

// Node is one node of the restricted AST. Reads are the incoming edges.
type Node struct {
	ID        NodeID          `json:"id"`
	Kind      NodeKind        `json:"kind"`
	AgentKind wfsubagent.Kind `json:"agent_kind,omitempty"`
	Prompt    string          `json:"prompt,omitempty"`
	Reads     []NodeID        `json:"reads,omitempty"`
	Schema    json.RawMessage `json:"schema,omitempty"`
}

// Def is one workflow definition.
type Def struct {
	Name  string `json:"name"`
	Nodes []Node `json:"nodes"`
}

// Topology is the validated layering.
type Topology struct {
	Order  []NodeID
	Layers [][]NodeID
}

// Validate checks limits, dependencies and cycles, then layers the graph.
func Validate(def Def) (*Topology, error) {
	if def.Name == "" {
		return nil, defErr(wfcore.WF5202, "workflow name is empty")
	}
	if len(def.Nodes) == 0 {
		return nil, defErr(wfcore.WF5202, "workflow has no nodes")
	}
	if len(def.Nodes) > MaxNodes {
		return nil, defErr(wfcore.WF5202, fmt.Sprintf("%d nodes exceed max %d", len(def.Nodes), MaxNodes))
	}
	byID := make(map[NodeID]Node, len(def.Nodes))
	for _, n := range def.Nodes {
		if n.ID == "" {
			return nil, defErr(wfcore.WF5202, "node id is empty")
		}
		if _, dup := byID[n.ID]; dup {
			return nil, defErr(wfcore.WF5202, "duplicate node id "+string(n.ID))
		}
		switch n.Kind {
		case NodeAgent, NodeVerifier, NodeAggregate:
		default:
			return nil, defErr(wfcore.WF5202, "unknown node kind "+string(n.Kind))
		}
		byID[n.ID] = n
	}
	for _, n := range def.Nodes {
		for _, r := range n.Reads {
			if _, ok := byID[r]; !ok {
				return nil, defErr(wfcore.WF5202,
					fmt.Sprintf("node %s reads unknown node %s", n.ID, r))
			}
		}
	}

	// Kahn's algorithm with the layer of a node = 1 + max(layer of reads).
	indegree := make(map[NodeID]int, len(def.Nodes))
	for _, n := range def.Nodes {
		indegree[n.ID] = len(n.Reads)
	}
	var layers [][]NodeID
	remaining := len(def.Nodes)
	done := map[NodeID]bool{}
	for remaining > 0 {
		var layer []NodeID
		for _, n := range def.Nodes {
			if done[n.ID] {
				continue
			}
			ready := true
			for _, r := range n.Reads {
				if !done[r] {
					ready = false
					break
				}
			}
			if ready {
				layer = append(layer, n.ID)
			}
		}
		if len(layer) == 0 {
			return nil, defErr(wfcore.WF5201, "workflow has a dependency cycle")
		}
		sort.Slice(layer, func(i, j int) bool { return layer[i] < layer[j] })
		for _, id := range layer {
			done[id] = true
		}
		layers = append(layers, layer)
		remaining -= len(layer)
	}
	order := make([]NodeID, 0, len(def.Nodes))
	for _, l := range layers {
		order = append(order, l...)
	}
	return &Topology{Order: order, Layers: layers}, nil
}

// GraphHash is the canonical SHA-256 of a definition. Nodes and reads are
// sorted, so formatting or ordering changes do not alter the hash.
func GraphHash(def Def) string {
	norm := Def{Name: def.Name, Nodes: make([]Node, len(def.Nodes))}
	copy(norm.Nodes, def.Nodes)
	sort.Slice(norm.Nodes, func(i, j int) bool { return norm.Nodes[i].ID < norm.Nodes[j].ID })
	for i := range norm.Nodes {
		reads := append([]NodeID(nil), norm.Nodes[i].Reads...)
		sort.Slice(reads, func(a, b int) bool { return reads[a] < reads[b] })
		norm.Nodes[i].Reads = reads
	}
	b, _ := json.Marshal(norm)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Parse decodes the restricted AST. Unknown kinds, fields or trailing data are
// WF5203: the wire form can only express the AST, never code.
func Parse(raw []byte) (Def, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var def Def
	if err := dec.Decode(&def); err != nil {
		return Def{}, defErr(wfcore.WF5203, "not a restricted workflow AST: "+err.Error())
	}
	if dec.More() {
		return Def{}, defErr(wfcore.WF5203, "trailing data after the workflow AST")
	}
	for _, n := range def.Nodes {
		switch n.Kind {
		case NodeAgent, NodeVerifier, NodeAggregate:
		default:
			return Def{}, defErr(wfcore.WF5203, "unknown node kind "+string(n.Kind))
		}
	}
	return def, nil
}

// MaxNodes is the hard node limit.
const MaxNodes = 64

func defErr(code wfcore.WFCode, msg string) error {
	return &wfcore.WFError{Code: code, Op: "workflow", Msg: msg}
}
