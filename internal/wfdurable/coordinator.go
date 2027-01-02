package wfdurable

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Priority orders admission when the queue is contended.
type Priority int

const (
	PriorityBackground Priority = iota
	PriorityNormal
	PriorityInteractive
)

// BatchStorage is a Storage that can write several commits in one transaction.
type BatchStorage interface {
	Storage
	CommitBatch([]*Commit) error
}

// CoordinatorStats is a snapshot of the write path.
type CoordinatorStats struct {
	Admitted    uint64
	Batches     uint64
	Commits     uint64
	QueueFull   uint64
	WriteErrors uint64
	Timeouts    uint64
}

// CoordinatorOptions bounds the process-wide write path.
type CoordinatorOptions struct {
	MaxInFlight   int
	MaxBatch      int
	MaxBatchWrite time.Duration
	Workers       int
}

func (o CoordinatorOptions) withDefaults() CoordinatorOptions {
	if o.MaxInFlight <= 0 {
		o.MaxInFlight = 4096
	}
	if o.MaxBatch <= 0 {
		o.MaxBatch = 256
	}
	if o.MaxBatchWrite <= 0 {
		o.MaxBatchWrite = 30 * time.Second
	}
	if o.Workers <= 0 {
		o.Workers = min(runtime.GOMAXPROCS(0), 8)
	}
	return o
}

type coordJob struct {
	store   BatchStorage
	commit  *Commit
	publish func() error
	done    chan error
	prio    Priority
}

// Coordinator batches admitted commits, writes one batch per store at a time,
// and publishes them in Seq order. It is process-wide and safe for concurrent
// use by every Session.
type Coordinator struct {
	opts    CoordinatorOptions
	in      chan *coordJob
	sem     chan struct{}
	workers chan struct{}

	startOnce sync.Once
	storeMu   sync.Mutex
	stores    map[BatchStorage]*storeState

	admitted    atomic.Uint64
	batches     atomic.Uint64
	commits     atomic.Uint64
	queueFull   atomic.Uint64
	writeErrors atomic.Uint64
	timeouts    atomic.Uint64
}

var processCoordinator = NewCoordinator(CoordinatorOptions{})

// NewCoordinator builds a coordinator. The drain loop starts on first use.
func NewCoordinator(opts CoordinatorOptions) *Coordinator {
	o := opts.withDefaults()
	return &Coordinator{
		opts:    o,
		in:      make(chan *coordJob, o.MaxInFlight),
		sem:     make(chan struct{}, o.MaxInFlight),
		workers: make(chan struct{}, o.Workers),
		stores:  map[BatchStorage]*storeState{},
	}
}

// DefaultCoordinator is the process-wide coordinator used by Session.
func DefaultCoordinator() *Coordinator { return processCoordinator }

// Stats returns a snapshot of write-path counters.
func (c *Coordinator) Stats() CoordinatorStats {
	return CoordinatorStats{
		Admitted: c.admitted.Load(), Batches: c.batches.Load(), Commits: c.commits.Load(),
		QueueFull: c.queueFull.Load(), WriteErrors: c.writeErrors.Load(), Timeouts: c.timeouts.Load(),
	}
}

// Acquire reserves admission capacity before the mutation line is taken. It is
// the only backpressure point; a background caller is rejected immediately.
func (c *Coordinator) Acquire(ctx context.Context, p Priority) error {
	if p == PriorityBackground {
		select {
		case c.sem <- struct{}{}:
			c.admitted.Add(1)
			return nil
		default:
			c.queueFull.Add(1)
			return &wfcore.WFError{Code: wfcore.WF7012, Op: "commit_queue_full",
				Msg: "background commit rejected: admission queue is full"}
		}
	}
	select {
	case c.sem <- struct{}{}:
		c.admitted.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release returns a token when no job was created.
func (c *Coordinator) Release() { <-c.sem }

// Enqueue hands one admitted commit to the drain loop. The caller holds a token,
// so the send cannot block.
func (c *Coordinator) Enqueue(st BatchStorage, cm *Commit, publish func() error, p Priority) *coordJob {
	c.startOnce.Do(func() { go c.run() })
	j := &coordJob{store: st, commit: cm, publish: publish, done: make(chan error, 1), prio: p}
	c.in <- j
	return j
}

// Wait blocks until the job is durable and published, or ctx fires.
func (c *Coordinator) Wait(ctx context.Context, j *coordJob) error {
	select {
	case err := <-j.done:
		return err
	case <-ctx.Done():
		// The outcome is unknown: the commit may still become durable. Keep the
		// context.Canceled identity when the caller canceled ctx so interrupted
		// turns are reported as cancelled rather than storage failures, while
		// retaining the WF7007 code in the message for diagnostics.
		return fmt.Errorf("%w: commit may or may not be durable; aborted on context cancel (%s)", context.Canceled, wfcore.WF7007)
	}
}

// WaitSync waits unconditionally until the job is published, bounded by
// maxBatchWrite. It is used by CommitSync, which holds the line across the wait.
func (c *Coordinator) WaitSync(j *coordJob) error {
	timer := time.NewTimer(c.opts.MaxBatchWrite)
	defer timer.Stop()
	select {
	case err := <-j.done:
		return err
	case <-timer.C:
		c.timeouts.Add(1)
		return &wfcore.WFError{Code: wfcore.WF7002, Op: "storage_failure",
			Msg: "commit did not complete within maxBatchWrite"}
	}
}

func (c *Coordinator) run() {
	for {
		first := <-c.in
		batch := []*coordJob{first}
	drain:
		for len(batch) < c.opts.MaxBatch {
			select {
			case j := <-c.in:
				batch = append(batch, j)
			default:
				break drain
			}
		}
		c.dispatch(batch)
	}
}

func (c *Coordinator) dispatch(batch []*coordJob) {
	groups := map[BatchStorage][]*coordJob{}
	for _, j := range batch {
		groups[j.store] = append(groups[j.store], j)
	}
	for store, jobs := range groups {
		st := c.stateFor(store)
		st.mu.Lock()
		ticket := st.next
		st.next++
		st.mu.Unlock()
		c.workers <- struct{}{}
		go func(store BatchStorage, jobs []*coordJob, st *storeState, ticket uint64) {
			defer func() { <-c.workers }()
			// Batches for one store publish in dispatch order, not in the order
			// goroutines happen to acquire a lock.
			st.mu.Lock()
			for st.serving != ticket {
				st.cond.Wait()
			}
			st.mu.Unlock()
			c.flush(store, jobs)
			st.mu.Lock()
			st.serving++
			st.cond.Broadcast()
			st.mu.Unlock()
		}(store, jobs, st, ticket)
	}
}

func (c *Coordinator) flush(store BatchStorage, jobs []*coordJob) {

	sort.Slice(jobs, func(i, j int) bool { return jobs[i].commit.Seq < jobs[j].commit.Seq })
	commits := make([]*Commit, len(jobs))
	for i, j := range jobs {
		commits[i] = j.commit
	}
	c.batches.Add(1)
	c.commits.Add(uint64(len(jobs)))
	if err := store.CommitBatch(commits); err != nil {
		c.writeErrors.Add(1)
		for _, j := range jobs {
			j.done <- err
			c.Release()
		}
		return
	}
	for _, j := range jobs {
		var err error
		if j.publish != nil {
			err = j.publish()
		}
		j.done <- err
		c.Release()
	}
}

type storeState struct {
	mu      sync.Mutex
	cond    *sync.Cond
	next    uint64
	serving uint64
}

func (c *Coordinator) stateFor(store BatchStorage) *storeState {
	c.storeMu.Lock()
	defer c.storeMu.Unlock()
	st := c.stores[store]
	if st == nil {
		st = &storeState{}
		st.cond = sync.NewCond(&st.mu)
		c.stores[store] = st
	}
	return st
}
