package message

// SessionEvent is the minimal message-layer event shape used by Project.
// Issue 0105 will extend the durable session event type around this.
type SessionEvent struct {
	Kind string
	Turn *Turn
}

// Projection is the validated, read-only view over a conversation log.
type Projection interface {
	Messages() []Message
}

type projection struct {
	msgs []Message
}

func (p *projection) Messages() []Message { return append([]Message{}, p.msgs...) }

// Project turns a session log into a Projection by validating every turn.
// It copies every item in order and never drops, filters or reorders anything:
// invalid input is an error (WF4xxx), not a silent removal.
func Project(log []SessionEvent) (Projection, error) {
	msgs := make([]Message, 0)
	for _, ev := range log {
		if ev.Turn == nil {
			continue
		}
		if err := ValidateTurn(ev.Turn); err != nil {
			return nil, err
		}
		msgs = append(msgs, ev.Turn.Items...)
	}
	return &projection{msgs: msgs}, nil
}

// Len reports the number of projected messages.
func (p *projection) Len() int { return len(p.msgs) }
