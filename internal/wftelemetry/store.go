package wftelemetry

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/crayonlu/wonderful/internal/wfdb"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// Store is the local SQLite sink. Emit never blocks and never fails: a full
// queue, a closed store or a write error increments the drop counter, because
// telemetry must not be able to break a run.
type Store struct {
	db   *sql.DB
	path string
	q    chan Event
	done chan struct{}

	dropped     atomic.Int64
	written     atomic.Int64
	attrDropped atomic.Int64

	mu      sync.Mutex
	closeIn bool
}

// Options tune the store.
type Options struct {
	// QueueSize bounds buffered events (default 4096).
	QueueSize int
}

// OpenStore creates or opens the telemetry database under dir.
func OpenStore(dir string, opts Options) (*Store, error) {
	if opts.QueueSize <= 0 {
		opts.QueueSize = 4096
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "telemetry.db")
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", path)
	wfdb.Secure(dsn)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path, q: make(chan Event, opts.QueueSize), done: make(chan struct{})}
	go s.loop()
	return s, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS spans (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  ts_ms       INTEGER NOT NULL,
  dur_ms      INTEGER NOT NULL,
  session_id  TEXT    NOT NULL,
  turn_id     TEXT    NOT NULL,
  kind        TEXT    NOT NULL,
  name        TEXT    NOT NULL,
  attrs_json  TEXT    NOT NULL
);
CREATE INDEX IF NOT EXISTS spans_session ON spans(session_id);
CREATE INDEX IF NOT EXISTS spans_kind ON spans(kind);
`

// Emit queues one schema-checked event. Unknown attributes are dropped and
// counted; an undeclared kind is dropped outright. Emit never blocks and never
// fails, because telemetry must not be able to break a run.
func (s *Store) Emit(e Event) {
	if _, ok := allowedAttrs[e.Kind]; !ok {
		s.dropped.Add(1)
		return
	}
	attrs, dropped := Sanitize(e)
	if dropped > 0 {
		s.attrDropped.Add(int64(dropped))
	}
	e.Attrs = attrs
	s.enqueue(e)
}

// EmitUnchecked queues an event without eager schema filtering. Unknown
// attributes are still dropped at write time by Sanitize and increment
// DroppedAttrs, so attrs_json never contains a key outside the schema. It is
// the escape hatch used to test the schema rejection path (AC-9).
func (s *Store) EmitUnchecked(e Event) {
	if e.Attrs == nil {
		e.Attrs = map[string]Attr{}
	}
	s.enqueue(e)
}

func (s *Store) enqueue(e Event) {
	s.mu.Lock()
	closed := s.closeIn
	s.mu.Unlock()
	if closed {
		s.dropped.Add(1)
		return
	}
	select {
	case s.q <- e:
	default:
		s.dropped.Add(1)
	}
}

// Close flushes what is queued and closes the database.
func (s *Store) Close() error {
	s.mu.Lock()
	if s.closeIn {
		s.mu.Unlock()
		return nil
	}
	s.closeIn = true
	close(s.q)
	s.mu.Unlock()
	<-s.done
	return s.db.Close()
}

// Path is the database file.
func (s *Store) Path() string { return s.path }

// Dropped is the number of events discarded (queue full or store closed).
func (s *Store) Dropped() int64 { return s.dropped.Load() }

// DroppedAttrs is the number of attribute keys removed because they are outside
// the event kind's schema. Both Emit and EmitUnchecked count them here
// (issue 0003 AC-9).
func (s *Store) DroppedAttrs() int64 { return s.attrDropped.Load() }

// PruneOlderThan deletes rows whose event start is older than cutoff and returns
// the number deleted. Retention is per row, not per database file, so a
// long-lived database does not accumulate years of spans (issue 0003 retention).
func (s *Store) PruneOlderThan(cutoff time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closeIn {
		return 0, fmt.Errorf("store closed")
	}
	res, err := s.db.Exec(`DELETE FROM spans WHERE ts_ms < ?`, cutoff.UnixMilli())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return n, err
}

func (s *Store) loop() {
	defer close(s.done)
	batch := make([]Event, 0, 64)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.write(batch); err != nil {
			s.dropped.Add(int64(len(batch)))
		} else {
			s.written.Add(int64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case e, ok := <-s.q:
			if !ok {
				flush()
				return
			}
			batch = append(batch, e)
			if len(batch) >= 64 {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

// write persists one batch in a single transaction.
func (s *Store) write(batch []Event) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO spans(ts_ms,dur_ms,session_id,turn_id,kind,name,attrs_json) VALUES(?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, e := range batch {
		attrs, droppedAttrs := Sanitize(e)
		if droppedAttrs > 0 {
			s.attrDropped.Add(int64(droppedAttrs))
		}
		doc := make(map[string]any, len(attrs))
		for k, v := range attrs {
			doc[k] = attrJSON(v)
		}
		b, err := json.Marshal(doc)
		if err != nil {
			continue
		}
		ts := e.Start.UnixMilli()
		if e.Start.IsZero() {
			ts = time.Now().UnixMilli()
		}
		if _, err := stmt.Exec(ts, e.Dur.Milliseconds(), e.Session, e.Turn, string(e.Kind), e.Name, string(b)); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// attrJSON renders one attribute as a JSON scalar.
func attrJSON(v Attr) any {
	switch v.K {
	case AttrBool:
		return v.B
	case AttrInt:
		return v.I
	default:
		return v.S
	}
}

// StoredSpan is one persisted telemetry row.
type StoredSpan struct {
	Kind  string
	Name  string
	Attrs map[string]any
}

// Spans reads back persisted spans (for inspection and the schema contract).
func (s *Store) Spans() ([]StoredSpan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT kind, name, attrs_json FROM spans ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredSpan
	for rows.Next() {
		var st StoredSpan
		var raw string
		if err := rows.Scan(&st.Kind, &st.Name, &raw); err != nil {
			return nil, err
		}
		st.Attrs = map[string]any{}
		if err := json.Unmarshal([]byte(raw), &st.Attrs); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// Summary is what `wf doctor` reports.
type Summary struct {
	Sessions     int64            `json:"sessions"`
	Spans        int64            `json:"spans"`
	Events       int64            `json:"events"`
	DBBytes      int64            `json:"db_bytes"`
	P95LLMMs     int64            `json:"p95_llm_ms"`
	TopTools     []ToolCount      `json:"top_tools"`
	CacheHitRate float64          `json:"cache_hit_ratio"`
	Dropped      int64            `json:"dropped_events"`
	ByKind       map[string]int64 `json:"by_kind"`
}

// ToolCount is one entry of the slowest/most used tool list.
type ToolCount struct {
	Tool    string `json:"tool"`
	Count   int64  `json:"count"`
	TotalMs int64  `json:"total_ms"`
}

// Summary computes the doctor view. It opens its own read connection, so it also
// works after Close and from a different process reading the same file.
func (s *Store) Summary() (Summary, error) {
	db, err := sql.Open("sqlite", "file:"+s.path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return Summary{}, err
	}
	defer db.Close()
	return summaryOf(db, s.path, s.dropped.Load())
}

func summaryOf(db *sql.DB, path string, dropped int64) (Summary, error) {
	out := Summary{ByKind: map[string]int64{}, Dropped: dropped, CacheHitRate: -1}
	rows, err := db.Query(`SELECT kind, COUNT(*) FROM spans GROUP BY kind`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return out, err
		}
		out.ByKind[k] = n
		out.Spans += n
	}
	rows.Close()
	_ = db.QueryRow(`SELECT COUNT(DISTINCT session_id) FROM spans`).Scan(&out.Sessions)
	if st, err := os.Stat(path); err == nil {
		out.DBBytes = st.Size()
	}
	// p95 of llm.request durations (nearest-rank).
	if v, err := percentile(db, string(KindLLM), 95); err == nil {
		out.P95LLMMs = v
	}
	if v, err := topTools(db, 5); err == nil {
		out.TopTools = v
	}
	// Cache hit ratio over the whole store.
	var cached, prompt sql.NullInt64
	_ = db.QueryRow(`SELECT SUM(json_extract(attrs_json,'$.cached_tokens')),
		SUM(json_extract(attrs_json,'$.prompt_tokens')) FROM spans WHERE kind=?`, string(KindLLM)).
		Scan(&cached, &prompt)
	if prompt.Valid && prompt.Int64 > 0 {
		out.CacheHitRate = CacheHitRatio(cached.Int64, prompt.Int64)
	}
	return out, nil
}

func percentile(db *sql.DB, kind string, p int) (int64, error) {
	rows, err := db.Query(`SELECT dur_ms FROM spans WHERE kind=? ORDER BY dur_ms`, kind)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var all []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			return 0, err
		}
		all = append(all, d)
	}
	if len(all) == 0 {
		return 0, nil
	}
	idx := (p*len(all) + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > len(all) {
		idx = len(all)
	}
	return all[idx-1], nil
}

func topTools(db *sql.DB, n int) ([]ToolCount, error) {
	rows, err := db.Query(`SELECT name, COUNT(*), SUM(dur_ms) FROM spans WHERE kind=?
		GROUP BY name ORDER BY SUM(dur_ms) DESC LIMIT ?`, string(KindTool), n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ToolCount
	for rows.Next() {
		var tc ToolCount
		var total sql.NullInt64
		if err := rows.Scan(&tc.Tool, &tc.Count, &total); err != nil {
			return nil, err
		}
		tc.TotalMs = total.Int64
		out = append(out, tc)
	}
	return out, nil
}
