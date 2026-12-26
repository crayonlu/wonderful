package wfteam

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Durable binds a Board to a session's durable log: every mutation is appended
// as a team entry and the log plus the in-memory board move together.
//
// All mutations run inside a single session commit callback: the board is
// rebuilt from the committed durable entries at that serialization point,
// updated, and its events are appended atomically. A failed commit leaves both
// the log and the in-memory board unchanged, and two Durable handles on the
// same session never mint duplicate task ids or apply stale CAS updates.
type Durable struct {
	mu   sync.Mutex
	b    *Board
	sess *wfdurable.Session
	conv wfdurable.ConversationID
	opts Options
}

// LoadDurable replays the team entries of a conversation into a board.
func LoadDurable(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID, opts Options) (*Durable, error) {
	_ = ctx
	return &Durable{b: Replay(readTeamEvents(sess, conv), opts), sess: sess, conv: conv, opts: opts}, nil
}

// Board exposes the in-memory board (list/get helpers). Reads refresh from
// the durable log when other handles may have committed since.
func (d *Durable) Board() *Board { return d.b }

// Refresh reloads the board in place from the committed durable log.
func (d *Durable) Refresh() {
	d.mu.Lock()
	defer d.mu.Unlock()
	fresh := Replay(readTeamEvents(d.sess, d.conv), d.opts)
	d.b.replaceFrom(fresh)
}

// Create adds a task atomically with its durable log append.
func (d *Durable) Create(ctx context.Context, subject, description string, blockedBy, scopes []string) (Task, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out Task
	var committed *Board
	_, err := d.sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		fresh := Replay(readTeamEvents(d.sess, d.conv), d.opts)
		t, err := fresh.Create(subject, description, blockedBy, scopes)
		if err != nil {
			return err
		}
		appendEvents(tx, d.conv, fresh.Drain())
		out, committed = t, fresh
		return nil
	})
	if err != nil {
		return Task{}, err
	}
	d.b.replaceFrom(committed)
	d.b.fire([]Notice{{Kind: NoticeCreated, Task: out}})
	return out, nil
}

// Update applies a CAS mutation atomically with its durable log append.
func (d *Durable) Update(ctx context.Context, caller, id string, expected uint64, act Action) (Result, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	prev, _ := d.b.Get(id)
	var out Result
	var committed *Board
	_, err := d.sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		fresh := Replay(readTeamEvents(d.sess, d.conv), d.opts)
		r, err := fresh.Update(caller, id, expected, act)
		if err != nil {
			return err
		}
		appendEvents(tx, d.conv, fresh.Drain())
		out, committed = r, fresh
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	d.b.replaceFrom(committed)
	d.b.fire(d.b.NoticesForUpdate(caller, prev, out, act))
	return out, nil
}

func appendEvents(tx *wfdurable.Tx, conv wfdurable.ConversationID, events []Event) {
	for _, ev := range events {
		tx.Append(conv, wfdurable.KindTeam, 1, nil, ev)
	}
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
