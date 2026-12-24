package wfdurable

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Session is one mutation line over a Storage. Admission (identity + order) is
// serialized by line; durability and publication run in the shared Coordinator
// so other conversations can commit while a batch is in flight.
type Session struct {
	line  sync.Mutex
	view  sync.RWMutex
	store Storage
	batch BatchStorage
	coord *Coordinator
	prio  Priority

	seq         Seq
	nextEnt     EntryID
	nextSub     SubmissionID
	entries     []Entry
	index       map[ConversationID][]Entry
	cache       map[ConversationID][]message.Message
	docs        map[docKey]Document
	subs        []Submission
	byReq       map[reqKey]SubmissionID
	pending     map[reqKey]SubmissionID
	truncated   map[ConversationID]bool
	tail        int
	page        IncrementalStorage
	closed      bool
	inflight    sync.WaitGroup
	lastUsed    atomic.Int64
	redactor    atomic.Value // func(string) string
	deferredMu  sync.Mutex
	deferred    []deferredCommit
	deferredSeq Seq
}

type deferredCommit struct {
	commit *Commit
	timer  *time.Timer
}

type docKey struct {
	conv ConversationID
	kind string
}
type reqKey struct {
	conv      ConversationID
	requestID string
}

// Open loads the materialized state and uses the process-wide coordinator.
func Open(store Storage) (*Session, error) {
	return OpenWithCoordinator(store, DefaultCoordinator())
}

// OpenWithCoordinator is Open with an explicit coordinator (tests, Manager).
func OpenWithCoordinator(store Storage, coord *Coordinator) (*Session, error) {
	const tail = 512
	var st *State
	var err error
	if inc, ok := store.(IncrementalStorage); ok {
		st, err = inc.LoadIncremental(LoadOptions{TailPerConv: tail})
	} else {
		st, err = store.Load()
	}
	if err != nil {
		return nil, err
	}
	batch, ok := store.(BatchStorage)
	if !ok {
		batch = serialBatch{store}
	}
	s := &Session{
		store: store, batch: batch, coord: coord, prio: PriorityNormal,
		seq: st.Seq, nextEnt: st.NextEntry, nextSub: st.NextSubmission, tail: tail,
		index: map[ConversationID][]Entry{}, cache: map[ConversationID][]message.Message{},
		docs: map[docKey]Document{}, byReq: map[reqKey]SubmissionID{},
		pending: map[reqKey]SubmissionID{}, truncated: map[ConversationID]bool{},
	}
	if inc, ok := store.(IncrementalStorage); ok {
		s.page = inc
	}
	for conv, on := range st.Truncated {
		s.truncated[conv] = on
	}
	for _, e := range st.Entries {
		s.entries = append(s.entries, e)
		s.index[e.Conversation] = append(s.index[e.Conversation], e)
	}
	for _, d := range st.Documents {
		s.docs[docKey{d.Conversation, d.Kind}] = d
	}
	for _, sub := range st.Submissions {
		s.subs = append(s.subs, sub)
		if sub.RequestID != "" {
			s.byReq[reqKey{sub.Conversation, sub.RequestID}] = sub.ID
		}
	}
	return s, nil
}

// serialBatch adapts a Storage without CommitBatch.
type serialBatch struct{ Storage }

func (s serialBatch) CommitBatch(batch []*Commit) error {
	for _, c := range batch {
		if err := s.Commit(c); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the storage. A Commit that returns before Close is already
// durable and published.
func (s *Session) Close() error {
	s.line.Lock()
	if s.closed {
		s.line.Unlock()
		return nil
	}
	s.closed = true
	s.line.Unlock()
	_ = s.Flush(context.Background())
	s.inflight.Wait()
	return s.store.Close()
}

// Seq returns the newest admitted sequence.
func (s *Session) Seq() Seq {
	s.line.Lock()
	defer s.line.Unlock()
	return s.seq
}

// Tx is the write surface of one atomic commit.
type Tx struct {
	s       *Session
	seq     Seq
	entBase EntryID
	subBase SubmissionID
	entries []Entry
	docs    []Document
	subs    []Submission
}

func (tx *Tx) empty() bool {
	return len(tx.entries) == 0 && len(tx.docs) == 0 && len(tx.subs) == 0
}

// Append adds one immutable entry and returns its reserved ID.
func (tx *Tx) Append(conv ConversationID, kind string, gen message.Generation, model []message.Message, data any) EntryID {
	id := tx.entBase + EntryID(len(tx.entries)) + 1
	// Every entry passes the redaction choke point here, so a custom append
	// (team board, control op, rewind marker, recovery) cannot bypass it.
	model = tx.s.redactMessages(model)
	raw, _ := tx.s.marshalRedacted(data)
	if data == nil {
		raw = nil
	}
	tx.entries = append(tx.entries, Entry{
		ID: id, Conversation: conv, Kind: kind, Model: model, Data: raw, Gen: gen, Seq: tx.seq,
	})
	return id
}

// PutDocumentRaw writes typed state without passing it through the redactor. It
// exists for one case: the continue snapshot must hold the exact outbound
// request bytes, otherwise it cannot be redelivered. Storing a redacted copy
// would silently change the request, and a redactor that mistakes the digest
// for a secret would corrupt the document. The value is still JSON and the
// database file is 0600.
func (tx *Tx) PutDocumentRaw(conv ConversationID, kind string, version uint32, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tx.docs = append(tx.docs, Document{Conversation: conv, Kind: kind, Version: version, Value: raw, UpdatedSeq: tx.seq})
	return nil
}

// PutDocument writes typed state. The value must be JSON-marshalable.
func (tx *Tx) PutDocument(conv ConversationID, kind string, version uint32, value any) error {
	raw, err := tx.s.marshalRedacted(value)
	if err != nil {
		return err
	}
	tx.docs = append(tx.docs, Document{Conversation: conv, Kind: kind, Version: version, Value: raw, UpdatedSeq: tx.seq})
	return nil
}

// Admit records a durably queued input. A repeated requestID returns the
// existing submission, whether it is already published or still reserved.
func (tx *Tx) Admit(conv ConversationID, requestID, kind, content string) (SubmissionID, bool) {
	if requestID != "" {
		key := reqKey{conv, requestID}
		tx.s.view.RLock()
		id, ok := tx.s.byReq[key]
		if !ok {
			id, ok = tx.s.pending[key]
		}
		tx.s.view.RUnlock()
		if ok {
			return id, false
		}
		for _, sub := range tx.subs {
			if sub.RequestID == requestID && sub.Conversation == conv {
				return sub.ID, false
			}
		}
	}
	id := tx.subBase + SubmissionID(len(tx.subs)) + 1
	tx.subs = append(tx.subs, Submission{
		ID: id, Conversation: conv, RequestID: requestID, Kind: kind,
		Content: content, Status: StatusQueued, Seq: tx.seq,
	})
	return id, true
}

// Commit admits fn under the line, releases the line, then waits off the line
// for durability and publication.
func (s *Session) Commit(ctx context.Context, fn func(*Tx) error) (Seq, error) {
	return s.CommitWith(ctx, fn, CommitOptions{})
}

// CommitWith is Commit with per-commit options (deferred persistence).
func (s *Session) CommitWith(ctx context.Context, fn func(*Tx) error, opts CommitOptions) (Seq, error) {
	return s.commit(ctx, fn, false, opts)
}

// CommitSync is the line-held variant used by Recover. It waits with the line
// held so a later Recover observes its closing records, and it waits
// unconditionally so cancellation cannot release the line before publication.
func (s *Session) CommitSync(ctx context.Context, fn func(*Tx) error) (Seq, error) {
	return s.commit(ctx, fn, true, CommitOptions{})
}

func (s *Session) commit(ctx context.Context, fn func(*Tx) error, syncWait bool, opts CommitOptions) (Seq, error) {
	if err := s.coord.Acquire(ctx, s.prio); err != nil {
		return 0, err
	}
	s.line.Lock()
	if s.closed {
		s.line.Unlock()
		s.coord.Release()
		return 0, &wfcore.WFError{Code: wfcore.WF7000, Op: "session_closed", Msg: "session is closed"}
	}
	if err := ctx.Err(); err != nil {
		s.line.Unlock()
		s.coord.Release()
		return 0, err
	}

	seq := s.seq + 1
	tx := &Tx{s: s, seq: seq, entBase: s.nextEnt, subBase: s.nextSub}
	if err := fn(tx); err != nil {
		s.line.Unlock()
		s.coord.Release()
		return 0, err
	}
	if tx.empty() {
		s.line.Unlock()
		s.coord.Release()
		return s.seq, nil
	}
	if opts.Persist == PersistDeferred && s.deferrable(tx) {
		s.line.Unlock()
		s.coord.Release()
		s.recordDeferred(tx, opts.WithinMS)
		return s.seq, nil
	}

	s.lastUsed.Store(time.Now().UnixNano())
	s.seq = seq
	s.nextEnt = tx.entBase + EntryID(len(tx.entries))
	s.nextSub = tx.subBase + SubmissionID(len(tx.subs))
	s.recordReservedReqs(tx)

	cm := &Commit{Seq: seq, TimeUnixMS: TimeNow().UnixMilli(),
		Entries: tx.entries, Documents: tx.docs, Submissions: tx.subs}
	s.inflight.Add(1)
	job := s.coord.Enqueue(s.batch, cm, func() error { return s.publish(tx) }, s.prio)
	if syncWait {
		err := s.coord.WaitSync(job)
		s.inflight.Done()
		s.line.Unlock()
		return seq, err
	}
	s.line.Unlock()
	err := s.coord.Wait(ctx, job)
	s.inflight.Done()
	return seq, err
}

// Flush stores every deferred commit in order.
func (s *Session) Flush(ctx context.Context) error {
	s.deferredMu.Lock()
	pending := s.deferred
	s.deferred = nil
	s.deferredMu.Unlock()
	for _, d := range pending {
		if d.timer != nil {
			d.timer.Stop()
		}
		if err := s.enqueueStored(ctx, d.commit); err != nil {
			return err
		}
	}
	return nil
}

// enqueueStored stores one docs-only deferred commit through the coordinator.
func (s *Session) enqueueStored(ctx context.Context, cm *Commit) error {
	if err := s.coord.Acquire(ctx, s.prio); err != nil {
		return err
	}
	s.line.Lock()
	defer s.line.Unlock()
	if s.closed {
		s.coord.Release()
		return &wfcore.WFError{Code: wfcore.WF7000, Op: "session_closed", Msg: "session is closed"}
	}
	s.lastUsed.Store(time.Now().UnixNano())
	cm.Seq = s.nextDeferredSeq()
	cm.TimeUnixMS = TimeNow().UnixMilli()
	job := s.coord.Enqueue(s.batch, cm, func() error { return s.publishDocs(cm) }, s.prio)
	s.coord.Release()
	return s.coord.Wait(ctx, job)
}

// deferrable reports whether a deferred commit may hold its writes for a
// flush: documents only, all already existing (latest-history).
func (s *Session) deferrable(tx *Tx) bool {
	if len(tx.docs) == 0 || len(tx.entries) != 0 || len(tx.subs) != 0 {
		return false
	}
	for _, d := range tx.docs {
		s.view.RLock()
		_, ok := s.docs[docKey{d.Conversation, d.Kind}]
		s.view.RUnlock()
		if !ok {
			return false
		}
	}
	return true
}

func (s *Session) recordDeferred(tx *Tx, withinMS int) {
	s.view.Lock()
	for _, d := range tx.docs {
		s.docs[docKey{d.Conversation, d.Kind}] = d
	}
	s.view.Unlock()
	s.deferredMu.Lock()
	for i := range s.deferred {
		if sameDocKeys(s.deferred[i].commit.Documents, tx.docs) {
			s.deferred[i].commit.Documents = tx.docs
			s.deferredMu.Unlock()
			return
		}
	}
	s.deferred = append(s.deferred, deferredCommit{
		commit: &Commit{Seq: s.seq, TimeUnixMS: TimeNow().UnixMilli(), Documents: tx.docs},
	})
	dc := &s.deferred[len(s.deferred)-1]
	s.deferredMu.Unlock()
	if withinMS > 0 {
		dc.timer = time.AfterFunc(time.Duration(withinMS)*time.Millisecond, func() {
			_ = s.Flush(context.Background())
		})
	}
}

func sameDocKeys(a, b []Document) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Conversation != b[i].Conversation || a[i].Kind != b[i].Kind {
			return false
		}
	}
	return true
}

func (s *Session) nextDeferredSeq() Seq {
	s.deferredMu.Lock()
	defer s.deferredMu.Unlock()
	if s.deferredSeq == 0 {
		s.deferredSeq = s.seq
	}
	s.deferredSeq++
	return s.deferredSeq
}

// publishDocs applies a docs-only commit to the published view.
func (s *Session) publishDocs(cm *Commit) error {
	s.view.Lock()
	defer s.view.Unlock()
	for _, d := range cm.Documents {
		s.docs[docKey{d.Conversation, d.Kind}] = d
	}
	return nil
}

// recordReservedReqs moves reserved request IDs into pendingReq under view
// while the line is still held; publication clears them into byReq.
func (s *Session) recordReservedReqs(tx *Tx) {
	s.view.Lock()
	for _, sub := range tx.subs {
		if sub.RequestID != "" {
			s.pending[reqKey{sub.Conversation, sub.RequestID}] = sub.ID
		}
	}
	s.view.Unlock()
}

// Touch marks the session active, for idle unload bookkeeping.
func (s *Session) Touch() { s.lastUsed.Store(time.Now().UnixNano()) }

// LastUsed reports the newest admission time, for idle unload.
func (s *Session) LastUsed() time.Time {
	return time.Unix(0, s.lastUsed.Load())
}

// SetPriority changes the admission class used by later commits.
func (s *Session) SetPriority(p Priority) {
	s.line.Lock()
	s.prio = p
	s.line.Unlock()
}

// SetRedactor installs the redaction choke point for everything written to the
// log. A secret the model echoes into a message or a tool argument must not sit
// in the database in plaintext, so the bytes are redacted before Append.
func (s *Session) SetRedactor(f func(string) string) {
	if f == nil {
		s.redactor.Store(func(v string) string { return v })
		return
	}
	s.redactor.Store(f)
}

// redact applies the installed redactor (identity when unset).
func (s *Session) redact(v string) string {
	if f, ok := s.redactor.Load().(func(string) string); ok && f != nil {
		return f(v)
	}
	return v
}

// marshalRedacted encodes a payload and scrubs the encoded bytes. Working on the
// JSON text (rather than decoding and re-encoding) keeps the exact byte
// formatting when nothing matches, which the resend snapshot and replay
// equality depend on.
func (s *Session) marshalRedacted(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	red := s.redact(string(raw))
	if red == string(raw) {
		return raw, nil
	}
	return []byte(red), nil
}

// redactMessages returns a redacted copy of a model transcript. Only the text a
// model can echo is touched: assistant text, tool arguments and tool results.
func (s *Session) redactMessages(msgs []message.Message) []message.Message {
	if _, ok := s.redactor.Load().(func(string) string); !ok {
		return msgs
	}
	out := make([]message.Message, len(msgs))
	for i, m := range msgs {
		switch v := m.(type) {
		case message.ItemAssistant:
			c := make([]message.AssistantBlock, len(v.Content))
			for j, b := range v.Content {
				b.Text = s.redact(b.Text)
				c[j] = b
			}
			v.Content = c
			out[i] = v
		case message.ItemToolCall:
			if len(v.Arguments) > 0 {
				v.Arguments = message.JsonValue(s.redact(string(v.Arguments)))
			}
			out[i] = v
		case message.ItemToolResult:
			c := make([]message.Content, len(v.Content))
			for j, b := range v.Content {
				b.Text = s.redact(b.Text)
				c[j] = b
			}
			v.Content = c
			out[i] = v
		case message.ItemUser:
			c := make([]message.Content, len(v.Content))
			for j, b := range v.Content {
				b.Text = s.redact(b.Text)
				c[j] = b
			}
			v.Content = c
			out[i] = v
		default:
			out[i] = m
		}
	}
	return out
}
