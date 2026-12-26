package wfcontext

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Meter estimates tokens. 0201 will provide the calibrated implementation; this
// package only needs a monotonic estimate that is stable across processes.
type Meter interface {
	Estimate(msgs []message.Message) int
}

// Estimator is the default meter: 4 bytes per token plus a small per-item cost.
type Estimator struct{}

// Estimate implements Meter.
func (Estimator) Estimate(msgs []message.Message) int {
	n := 0
	for _, m := range msgs {
		n += 4 + tokensOf(itemText(m))
	}
	return n
}

func tokensOf(s string) int { return (len(s) + 3) / 4 }

// itemText returns the text a provider would see for one item.
func itemText(m message.Message) string {
	var b strings.Builder
	switch v := m.(type) {
	case message.ItemUser:
		for _, c := range v.Content {
			b.WriteString(c.Text)
		}
	case message.ItemAssistant:
		for _, c := range v.Content {
			b.WriteString(c.Text)
		}
	case message.ItemToolCall:
		b.WriteString(v.Name)
		b.Write(v.Arguments)
	case message.ItemToolResult:
		for _, c := range v.Content {
			b.WriteString(c.Text)
		}
	case message.ItemSummary:
		b.WriteString(v.Text)
	}
	return b.String()
}

// Plan is the pure compaction decision for one message view.
type Plan struct {
	// Head is the first user message, preserved verbatim.
	Head *message.ItemUser
	// Prefix is the region that will be summarised.
	Prefix []message.Message
	// Tail is kept verbatim.
	Tail []message.Message
	// FirstKept is the index of Tail in the input.
	FirstKept int
	// Prune holds the L1 replacements applied to Prefix.
	Prune []PruneOp
	// Digest identifies Prefix for precompute reuse.
	Digest [32]byte
}

// PruneOp replaces one tool result in the prefix with a skeleton.
type PruneOp struct {
	Index       int
	Replacement message.ItemToolResult
	Reclaimed   int
}

// CutPoint finds the index where the verbatim tail starts. It never splits a
// tool call from its result and never returns the first user message.
func CutPoint(msgs []message.Message, meter Meter, tailKeep int) (int, bool) {
	firstUser := firstUserIndex(msgs)
	if firstUser < 0 || firstUser == len(msgs)-1 {
		return 0, false
	}
	total := 0
	best := -1
	for i := len(msgs) - 1; i > firstUser; i-- {
		total += 4 + tokensOf(itemText(msgs[i]))
		if total < tailKeep {
			continue
		}
		if isCutCandidate(msgs, i) {
			best = i
			break
		}
	}
	if best < 0 {
		// Even the whole history is under the tail budget: cut right after the
		// head, keeping everything else.
		for i := firstUser + 2; i < len(msgs); i++ {
			if isCutCandidate(msgs, i) {
				best = i
				break
			}
		}
	}
	if best < 0 || best <= firstUser {
		return 0, false
	}
	if err := checkNoSplit(msgs, best); err != nil {
		return 0, false
	}
	return best, true
}

// isCutCandidate reports whether the tail may start at i. Only user and
// assistant items qualify: a tool result must stay with its call, and a tool
// call must stay with the assistant that emitted it.
func isCutCandidate(msgs []message.Message, i int) bool {
	switch msgs[i].(type) {
	case message.ItemUser, message.ItemAssistant:
		return true
	default:
		return false
	}
}

// checkNoSplit rejects a boundary that would orphan a call or a result.
func checkNoSplit(msgs []message.Message, cut int) error {
	before := map[message.ToolCallID]bool{}
	for _, m := range msgs[:cut] {
		if c, ok := m.(message.ItemToolCall); ok {
			before[c.ID] = true
		}
	}
	for _, m := range msgs[:cut] {
		if r, ok := m.(message.ItemToolResult); ok {
			delete(before, r.ID)
		}
	}
	if len(before) > 0 {
		return fmt.Errorf("cut at %d would orphan %d tool calls", cut, len(before))
	}
	// A result in the tail whose call is in the prefix would be orphaned too.
	callsAfter := map[message.ToolCallID]bool{}
	for _, m := range msgs[cut:] {
		if c, ok := m.(message.ItemToolCall); ok {
			callsAfter[c.ID] = true
		}
	}
	for _, m := range msgs[cut:] {
		if r, ok := m.(message.ItemToolResult); ok && !callsAfter[r.ID] {
			return fmt.Errorf("result %s in tail has its call in the prefix", r.ID)
		}
	}
	return nil
}

func firstUserIndex(msgs []message.Message) int {
	for i, m := range msgs {
		if u, ok := m.(message.ItemUser); ok && !message.IsSyntheticUser(u) {
			return i
		}
	}
	return -1
}

// BuildPlan computes the cut point and prune operations for msgs. It is pure.
func BuildPlan(msgs []message.Message, meter Meter, cfg Config) (*Plan, error) {
	cut, ok := CutPoint(msgs, meter, cfg.TailKeep)
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF4204, Op: "no_cut_point",
			Msg: "no valid compaction cut point", Hint: "keep more tail or extend the window"}
	}
	headIdx := firstUserIndex(msgs)
	if headIdx < 0 || cut <= headIdx+1 {
		// Head is preserved separately and excluded from the summary; cutting
		// right after it would summarise an empty prefix and send an empty
		// summariser request (caught by the strict proxy wire oracle).
		return nil, &wfcore.WFError{Code: wfcore.WF4204, Op: "no_cut_point",
			Msg: "cut point leaves an empty summary prefix", Hint: "keep more tail or extend the window"}
	}
	head := msgs[headIdx].(message.ItemUser)
	p := &Plan{
		Head:      &head,
		FirstKept: cut,
		Prefix:    append([]message.Message(nil), msgs[headIdx+1:cut]...),
		Tail:      append([]message.Message(nil), msgs[cut:]...),
	}
	p.Prune = PruneOps(p.Prefix, cfg, meter)
	p.Digest = digestMessages(p.Prefix)
	return p, nil
}

// PruneOps selects tool results in the prefix that L1 can collapse. It protects
// the most recent turns, the most recent tokens, and configured tools.
func PruneOps(prefix []message.Message, cfg Config, meter Meter) []PruneOp {
	if len(prefix) == 0 {
		return nil
	}
	protectedFrom := protectedStart(prefix, cfg.PruneProtectTurns, cfg.PruneProtectToken)
	keepTools := map[string]bool{}
	for _, t := range cfg.ProtectedTools {
		keepTools[t] = true
	}
	calls := map[message.ToolCallID]string{}
	for _, m := range prefix {
		if c, ok := m.(message.ItemToolCall); ok {
			calls[c.ID] = c.Name
		}
	}
	var ops []PruneOp
	reclaimed := 0
	for i, m := range prefix {
		if i >= protectedFrom {
			break
		}
		r, ok := m.(message.ItemToolResult)
		if !ok || len(r.Content) == 0 {
			continue
		}
		if keepTools[calls[r.ID]] {
			continue
		}
		text := itemText(r)
		got := tokensOf(text)
		if got < 64 {
			continue
		}
		ops = append(ops, PruneOp{Index: i, Replacement: skeleton(r, text), Reclaimed: got})
		reclaimed += got
		if reclaimed >= cfg.PruneBatch {
			break
		}
	}
	if reclaimed < cfg.PruneMinReclaim {
		return nil
	}
	return ops
}

// protectedStart returns the first index that must not be pruned: the smallest
// suffix that still holds the last N turns and the last N tokens.
func protectedStart(prefix []message.Message, turns, protectTokens int) int {
	if turns <= 0 && protectTokens <= 0 {
		return len(prefix)
	}
	seen, total := 0, 0
	for i := len(prefix) - 1; i >= 0; i-- {
		total += 4 + tokensOf(itemText(prefix[i]))
		if u, ok := prefix[i].(message.ItemUser); ok && !message.IsSyntheticUser(u) {
			seen++
		}
		if seen >= turns && total >= protectTokens {
			return i
		}
	}
	return 0
}

// skeleton is the replacement text for a pruned result: the error first line
// (for failures) plus size and a head line, so the model knows it was elided.
func skeleton(r message.ItemToolResult, text string) message.ItemToolResult {
	first := text
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	if len(first) > 200 {
		first = first[:200]
	}
	marker := fmt.Sprintf("[pruned: %d bytes; first line: %s]", len(text), strings.TrimSpace(first))
	out := r
	out.Content = []message.Content{{Type: "text", Text: marker}}
	return out
}

// ApplyPlan renders the summarised view:
// [head user, summary, runtime-state, tail]. It is pure.
func ApplyPlan(p *Plan, summary string, runtimeState string) []message.Message {
	out := make([]message.Message, 0, len(p.Tail)+3)
	if p.Head != nil {
		out = append(out, *p.Head)
	}
	if summary != "" {
		out = append(out, message.ItemSummary{FirstKept: p.FirstKept, Text: summary})
	}
	if runtimeState != "" {
		out = append(out, message.ItemUser{
			ID: "runtime-state", SyntheticReason: message.SyntheticCompaction,
			Content: []message.Content{{Type: "text", Text: runtimeState}},
		})
	}
	out = append(out, p.Tail...)
	return out
}

// ApplyPruneOnly renders the L1 view: the whole history with selected tool
// results collapsed. It is pure.
func ApplyPruneOnly(p *Plan, msgs []message.Message) []message.Message {
	out := append([]message.Message(nil), msgs...)
	for _, op := range p.Prune {
		idx := firstUserIndex(msgs) + 1 + op.Index
		if idx >= 0 && idx < len(out) {
			out[idx] = op.Replacement
		}
	}
	return out
}

func digestMessages(msgs []message.Message) [32]byte {
	h := sha256.New()
	for _, m := range msgs {
		b, _ := json.Marshal(m)
		h.Write(b)
		h.Write([]byte{0})
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}
