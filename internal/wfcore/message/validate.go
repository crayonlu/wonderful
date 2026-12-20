package message

// ValidateTurn checks the turn-level invariants and returns a WF4xxx MessageError.
func ValidateTurn(t *Turn) error {
	if t == nil {
		return nil
	}
	calls := map[ToolCallID]bool{}
	results := map[ToolCallID]int{}
	for _, it := range t.Items {
		if g, ok := generationOf(it); ok && g != t.Gen {
			return errStaleGeneration(g, t.Gen)
		}
		switch v := it.(type) {
		case ItemToolCall:
			if calls[v.ID] {
				return errDuplicateOrOrphanResult(v.ID)
			}
			calls[v.ID] = true
		case ItemToolResult:
			results[v.ID]++
		}
	}
	missing := make([]ToolCallID, 0)
	for id := range calls {
		if results[id] == 0 {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return errUnpairedToolCall(missing)
	}
	for id, n := range results {
		if n != 1 {
			return errDuplicateOrOrphanResult(id)
		}
		if !calls[id] {
			return errDuplicateOrOrphanResult(id)
		}
	}
	return nil
}

// IsPaired reports whether ValidateTurn accepts the turn.
func IsPaired(t *Turn) bool { return ValidateTurn(t) == nil }

// ValidateDeltaGeneration checks that a streamed delta's generation equals the
// current turn's generation. It only validates; it never drops anything.
func ValidateDeltaGeneration(current, delta Generation) error {
	if current != delta {
		return errStaleGeneration(delta, current)
	}
	return nil
}

// generationOf reports the generation carried by an item (if any).
func generationOf(it Item) (Generation, bool) {
	switch v := it.(type) {
	case ItemUser:
		return v.Gen, true
	case ItemAssistant:
		return v.Gen, true
	case ItemToolCall:
		return v.Gen, true
	case ItemToolResult:
		return v.Gen, true
	case ItemUnknown:
		return v.Gen, true
	default:
		return 0, false
	}
}
