package wfteam

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Durable binds a Board to a session's durable log: every mutation is appended
// as a team entry, so replay reconstructs the board exactly.
type Durable struct {
	b    *Board
	sess *wfdurable.Session
	conv wfdurable.ConversationID
}

// LoadDurable replays the team entries of a conversation into a board.
func LoadDurable(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID, opts Options) (*Durable, error) {
	events := readTeamEvents(sess, conv)
	board := Replay(events, opts)
	d := &Durable{b: board, sess: sess, conv: conv}
	// Nothing to write yet, but keep the drained queue clean.
	_ = ctx
	return d, nil
}

// Board exposes the in-memory board (list/get/claim helpers).
func (d *Durable) Board() *Board { return d.b }

// Create adds a task and appends the event to the durable log.
func (d *Durable) Create(ctx context.Context, subject, description string, blockedBy, scopes []string) (Task, error) {
	t, err := d.b.Create(subject, description, blockedBy, scopes)
	if err != nil {
		return t, err
	}
	return t, d.persist(ctx)
}

// Update applies a CAS mutation and appends the event.
func (d *Durable) Update(ctx context.Context, caller, id string, expected uint64, act Action) (Result, error) {
	r, err := d.b.Update(caller, id, expected, act)
	if err != nil {
		return r, err
	}
	return r, d.persist(ctx)
}

// persist drains new events and appends them in order.
func (d *Durable) persist(ctx context.Context) error {
	events := d.b.Drain()
	if len(events) == 0 {
		return nil
	}
	_, err := d.sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		for _, ev := range events {
			tx.Append(d.conv, wfdurable.KindTeam, 1, nil, ev)
		}
		return nil
	})
	return err
}

// readTeamEvents returns team entries in log order.
func readTeamEvents(sess *wfdurable.Session, conv wfdurable.ConversationID) []Event {
	var out []Event
	for _, e := range sess.Entries(conv) {
		if e.Kind != wfdurable.KindTeam {
			continue
		}
		var ev Event
		if err := json.Unmarshal(e.Data, &ev); err != nil {
			continue
		}
		out = append(out, ev)
	}
	return out
}
