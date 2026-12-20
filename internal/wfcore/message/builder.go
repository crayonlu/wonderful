package message

import "sort"

// TurnBuilder enforces ToolCall/ToolResult pairing while a Turn is being built.
// The only way to obtain a Turn is TurnBuilder.Finish(): Finish returns WF4001
// while any ToolCall is still unanswered.
type TurnBuilder struct {
	gen        Generation
	items      []Item
	open       map[ToolCallID]bool
	seenCall   map[ToolCallID]bool
	seenResult map[ToolCallID]bool
	finished   bool
}

// NewTurnBuilder starts a turn for one generation.
func NewTurnBuilder(gen Generation) *TurnBuilder {
	return &TurnBuilder{
		gen:        gen,
		open:       map[ToolCallID]bool{},
		seenCall:   map[ToolCallID]bool{},
		seenResult: map[ToolCallID]bool{},
	}
}

// Add appends one item, enforcing pairing and generation.
func (b *TurnBuilder) Add(it Item) error {
	if b.finished {
		return errBuilderDone()
	}
	if g, ok := generationOf(it); ok && g != b.gen {
		return errStaleGeneration(g, b.gen)
	}
	switch v := it.(type) {
	case ItemToolCall:
		if b.seenCall[v.ID] {
			return errDuplicateOrOrphanResult(v.ID)
		}
		b.seenCall[v.ID] = true
		b.open[v.ID] = true
	case ItemToolResult:
		if b.seenResult[v.ID] || !b.open[v.ID] {
			return errDuplicateOrOrphanResult(v.ID)
		}
		delete(b.open, v.ID)
		b.seenResult[v.ID] = true
	}
	b.items = append(b.items, it)
	return nil
}

// AddToolCall is a convenience wrapper for Add(ItemToolCall).
func (b *TurnBuilder) AddToolCall(tc ItemToolCall) error { return b.Add(tc) }

// AddToolResult is a convenience wrapper for Add(ItemToolResult).
func (b *TurnBuilder) AddToolResult(tr ItemToolResult) error { return b.Add(tr) }

// Finish returns the Turn, or WF4001 if any ToolCall has no ToolResult yet.
func (b *TurnBuilder) Finish() (*Turn, error) {
	missing := make([]ToolCallID, 0, len(b.open))
	for id := range b.open {
		missing = append(missing, id)
	}
	if len(missing) > 0 {
		sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
		return nil, errUnpairedToolCall(missing)
	}
	b.finished = true
	return &Turn{Gen: b.gen, Items: append([]Item{}, b.items...)}, nil
}

// ErrorToolResult is the one canonical way to turn a failed/blocked/truncated tool
// call into a ToolResult: IsError is always true.
func ErrorToolResult(id ToolCallID, gen Generation, text string) ItemToolResult {
	if text == "" {
		text = "tool call failed"
	}
	return ItemToolResult{ID: id, IsError: true, Content: []Content{{Text: text}}, Gen: gen}
}
