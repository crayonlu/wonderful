package wfschedule

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Target is where a cron delivery goes.
type Target struct {
	Kind    string `json:"kind"` // "session" | "new"
	Session string `json:"session,omitempty"`
}

// Rule is one durable cron rule.
type Rule struct {
	ID        string `json:"id"`
	Prompt    string `json:"prompt"`
	Target    Target `json:"target"`
	Timing    Timing `json:"timing"`
	NextAt    int64  `json:"next_at"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
}

// Job is one background job record.
type Job struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // running | idle | done | failed
}

// GoalPhase is the closed goal state set.
type GoalPhase string

const (
	GoalActive      GoalPhase = "active"
	GoalUserPaused  GoalPhase = "user_paused"
	GoalInfraPaused GoalPhase = "infra_paused"
	GoalBlocked     GoalPhase = "blocked"
	GoalComplete    GoalPhase = "complete"
	GoalCleared     GoalPhase = "cleared"
)

// GoalBlockReason is required whenever the phase is blocked.
type GoalBlockReason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// GoalSnapshot is the durable goal state.
type GoalSnapshot struct {
	ID                 string           `json:"id"`
	Objective          string           `json:"objective"`
	Phase              GoalPhase        `json:"phase"`
	BlockedReason      *GoalBlockReason `json:"blocked_reason,omitempty"`
	MaxGoalRounds      uint32           `json:"max_goal_rounds"`
	RoundsStarted      uint32           `json:"rounds_started"`
	Disarmed           bool             `json:"disarmed"`
	LastBlocker        string           `json:"last_blocker,omitempty"`
	ConsecutiveBlocked int              `json:"consecutive_blocked,omitempty"`
}

// Verdict is one self-check round's answer.
type Verdict struct {
	Kind      string // continue | complete | blocked
	NextSteps []string
	Evidence  []string
	Reason    *GoalBlockReason
}

// Options configures the scheduler.
type Options struct {
	StatePath          string
	DefaultTTLDays     int
	GoalMaxRounds      uint32
	BlockedAfterRounds int
	Now                func() time.Time
}

func (o Options) withDefaults() Options {
	if o.DefaultTTLDays <= 0 {
		o.DefaultTTLDays = 7
	}
	if o.GoalMaxRounds == 0 {
		o.GoalMaxRounds = 64
	}
	if o.BlockedAfterRounds <= 0 {
		o.BlockedAfterRounds = 3
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

type fileState struct {
	Rules    map[string]*Rule         `json:"rules"`
	Goals    map[string]*GoalSnapshot `json:"goals"`
	Jobs     map[string]*Job          `json:"jobs"`
	NextRule int                      `json:"next_rule"`
	NextGoal int                      `json:"next_goal"`
}

// Scheduler is goroutine-safe and persists after every mutation.
type Scheduler struct {
	mu    sync.Mutex
	opts  Options
	state fileState
}

// New loads (or creates) the durable state.
func New(opts Options) (*Scheduler, error) {
	opts = opts.withDefaults()
	s := &Scheduler{opts: opts, state: fileState{
		Rules: map[string]*Rule{}, Goals: map[string]*GoalSnapshot{}, Jobs: map[string]*Job{},
	}}
	if opts.StatePath == "" {
		return s, nil
	}
	b, err := os.ReadFile(opts.StatePath)
	if err == nil {
		if err := json.Unmarshal(b, &s.state); err != nil {
			return nil, err
		}
		if s.state.Rules == nil {
			s.state.Rules = map[string]*Rule{}
		}
		if s.state.Goals == nil {
			s.state.Goals = map[string]*GoalSnapshot{}
		}
		if s.state.Jobs == nil {
			s.state.Jobs = map[string]*Job{}
		}
	}
	return s, nil
}

func (s *Scheduler) save() error {
	if s.opts.StatePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.opts.StatePath), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.opts.StatePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.opts.StatePath)
}

// Schedule stores one durable rule.
func (s *Scheduler) Schedule(t Timing, prompt string, target Target) (string, error) {
	if err := t.Validate(); err != nil {
		return "", err
	}
	switch target.Kind {
	case "session":
		if target.Session == "" {
			return "", &wfcore.WFError{Code: wfcore.WF5302, Op: "schedule", Msg: "session target needs a session id"}
		}
	case "new":
	default:
		return "", &wfcore.WFError{Code: wfcore.WF5302, Op: "schedule", Msg: "unknown delivery target " + target.Kind}
	}
	now := s.opts.Now()
	next := t.Next(now)
	if next.IsZero() {
		return "", invalid("timing has no next fire time")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.NextRule++
	id := fmt.Sprintf("r%d", s.state.NextRule)
	s.state.Rules[id] = &Rule{
		ID: id, Prompt: prompt, Target: target, Timing: t, NextAt: next.Unix(),
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Duration(s.opts.DefaultTTLDays) * 24 * time.Hour).Unix(),
	}
	if err := s.save(); err != nil {
		return "", err
	}
	return id, nil
}

// List returns rules sorted by id.
func (s *Scheduler) List() []Rule {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Rule, 0, len(s.state.Rules))
	for _, r := range s.state.Rules {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Remove deletes one rule by id. Unknown ids are an error so a typo does not
// silently leave the rule in place.
func (s *Scheduler) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Rules[id]; !ok {
		return &wfcore.WFError{Code: wfcore.WF5301, Op: "schedule_remove",
			Msg: "unknown rule " + id, Hint: "call wf schedule list for the current ids"}
	}
	delete(s.state.Rules, id)
	return s.save()
}

// Due returns the rules ready at now, sorted by id; expired rules are removed.
func (s *Scheduler) Due(now time.Time) []Rule {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Rule
	removed := false
	for id, r := range s.state.Rules {
		if r.ExpiresAt > 0 && now.Unix() >= r.ExpiresAt {
			delete(s.state.Rules, id)
			removed = true
			continue
		}
		if now.Unix() >= r.NextAt {
			out = append(out, *r)
		}
	}
	if removed {
		// Expired deletions made in Due() must survive a process restart too.
		_ = s.save()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// DeliverDue delivers every due rule exactly once per fire time and advances it.
func (s *Scheduler) DeliverDue(ctx context.Context, now time.Time, deliver func(context.Context, Rule) error) (int, error) {
	due := s.Due(now)
	sent := 0
	for _, r := range due {
		if err := deliver(ctx, r); err != nil {
			return sent, err
		}
		s.mu.Lock()
		rule := s.state.Rules[r.ID]
		if rule != nil {
			next := advanceFireTime(rule.Timing, rule.NextAt, now)
			if next.IsZero() || (rule.ExpiresAt > 0 && next.Unix() >= rule.ExpiresAt) {
				delete(s.state.Rules, r.ID)
			} else {
				rule.NextAt = next.Unix()
			}
		}
		err := s.save()
		s.mu.Unlock()
		if err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// CreateGoal registers a long-running objective.
func (s *Scheduler) CreateGoal(objective string, maxRounds uint32) (string, error) {
	if objective == "" {
		return "", invalid("goal objective is empty")
	}
	if maxRounds == 0 {
		maxRounds = s.opts.GoalMaxRounds
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.NextGoal++
	id := fmt.Sprintf("g%d", s.state.NextGoal)
	s.state.Goals[id] = &GoalSnapshot{
		ID: id, Objective: objective, Phase: GoalActive, MaxGoalRounds: maxRounds,
	}
	if err := s.save(); err != nil {
		return "", err
	}
	return id, nil
}

// Goal returns a copy of one goal.
func (s *Scheduler) Goal(id string) (GoalSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.state.Goals[id]
	if !ok {
		return GoalSnapshot{}, false
	}
	return *g, true
}

// Round applies one verifier verdict to a goal.
func (s *Scheduler) Round(id string, v Verdict) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.state.Goals[id]
	if !ok {
		return goalMissing(id)
	}
	if g.Phase == GoalActive && g.Disarmed {
		return &wfcore.WFError{Code: wfcore.WF5306, Op: "goal_disarmed",
			Msg: "goal is disarmed after resume/fork; call resume"}
	}
	if g.Phase != GoalActive {
		return invalid("goal is not active: " + string(g.Phase))
	}
	if g.RoundsStarted >= g.MaxGoalRounds {
		s.blockLocked(g, "round-limit", "reached the round limit")
		return s.save()
	}
	switch v.Kind {
	case "continue":
		if len(v.NextSteps) == 0 {
			return invalid("continue verdict needs next_steps")
		}
		g.RoundsStarted++
		if g.RoundsStarted >= g.MaxGoalRounds {
			s.blockLocked(g, "round-limit", "reached the round limit")
		}
	case "complete":
		if len(v.Evidence) == 0 {
			return invalid("complete verdict needs evidence")
		}
		if len(v.NextSteps) > 0 || v.Reason != nil {
			return invalid("complete verdict must not carry next_steps or a blocker")
		}
		if !s.transition(g, GoalComplete) {
			return invalid("illegal transition to complete")
		}
	case "blocked":
		if v.Reason == nil || v.Reason.Code == "" || v.Reason.Message == "" {
			return &wfcore.WFError{Code: wfcore.WF5304, Op: "goal_blocked",
				Msg: "blocked verdict needs a non-empty reason"}
		}
		g.RoundsStarted++
		if v.Reason.Code == g.LastBlocker {
			g.ConsecutiveBlocked++
		} else {
			g.LastBlocker = v.Reason.Code
			g.ConsecutiveBlocked = 1
		}
		if g.ConsecutiveBlocked >= s.opts.BlockedAfterRounds {
			s.blockLocked(g, v.Reason.Code, v.Reason.Message)
		}
	default:
		return invalid("unknown verdict " + v.Kind)
	}
	return s.save()
}

func (s *Scheduler) blockLocked(g *GoalSnapshot, code, msg string) {
	if s.transition(g, GoalBlocked) {
		g.BlockedReason = &GoalBlockReason{Code: code, Message: msg}
		g.Disarmed = true
	}
}

// Pause moves an active goal to user_paused or infra_paused.
func (s *Scheduler) Pause(id string, infra bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.state.Goals[id]
	if !ok {
		return goalMissing(id)
	}
	phase := GoalUserPaused
	if infra {
		phase = GoalInfraPaused
	}
	if !s.transition(g, phase) {
		return invalid("illegal transition to " + string(phase))
	}
	g.Disarmed = true
	return s.save()
}

// Resume re-arms a paused or blocked goal.
func (s *Scheduler) Resume(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.state.Goals[id]
	if !ok {
		return goalMissing(id)
	}
	if !s.transition(g, GoalActive) {
		return invalid("goal cannot be resumed from " + string(g.Phase))
	}
	g.Disarmed = false
	g.BlockedReason = nil
	g.LastBlocker = ""
	g.ConsecutiveBlocked = 0
	return s.save()
}

// Clear keeps a tombstone for history.
func (s *Scheduler) Clear(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.state.Goals[id]
	if !ok {
		return goalMissing(id)
	}
	if !s.transition(g, GoalCleared) {
		return invalid("illegal transition to cleared")
	}
	g.Disarmed = true
	return s.save()
}

// transition enforces the closed state machine.
func (s *Scheduler) transition(g *GoalSnapshot, to GoalPhase) bool {
	allowed := map[GoalPhase][]GoalPhase{
		GoalActive:      {GoalUserPaused, GoalInfraPaused, GoalBlocked, GoalComplete, GoalCleared},
		GoalUserPaused:  {GoalActive, GoalCleared},
		GoalInfraPaused: {GoalActive, GoalCleared},
		GoalBlocked:     {GoalActive, GoalCleared},
		GoalComplete:    {GoalCleared},
		GoalCleared:     nil,
	}
	for _, p := range allowed[g.Phase] {
		if p == to {
			g.Phase = to
			return true
		}
	}
	return false
}

func goalMissing(id string) error {
	return &wfcore.WFError{Code: wfcore.WF5305, Op: "goal_missing", Msg: "unknown goal " + id}
}

// advanceFireTime computes the next future slot without drifting fixed
// intervals (TimingEvery) when a tick runs late, skipping missed slots instead
// of replaying a burst.
func advanceFireTime(t Timing, prevNext int64, now time.Time) time.Time {
	if t.Kind != TimingEvery {
		return t.Next(now)
	}
	next := t.Next(time.Unix(prevNext, 0))
	for i := 0; i < 100000 && !next.IsZero() && next.Unix() <= now.Unix(); i++ {
		next = t.Next(next)
	}
	return next
}
