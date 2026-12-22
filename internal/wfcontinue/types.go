// Package wfcontinue implements the `continue` resolver (issue 0404): a
// deterministic host-side reading of unfinished work plus a bounded auto loop.
// It never calls a model while resolving.
package wfcontinue

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Source is the authority tier a candidate came from.
type Source string

const (
	SourceGoal      Source = "goal"
	SourceTodo      Source = "todo"
	SourcePlan      Source = "plan"
	SourceRequest   Source = "last_request"
	SourceFailure   Source = "failure"
	SourceHandoff   Source = "handoff"
	SourceAssistant Source = "assistant_next_step"
	SourceRewind    Source = "rewind"
)

// TodoItem is one checklist entry.
type TodoItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// PlanState is the persisted plan gate view.
type PlanState struct {
	Approved bool       `json:"approved"`
	Steps    []TodoItem `json:"steps"`
}

// GoalRef is the goal summary continue reads.
type GoalRef struct {
	Objective string `json:"objective"`
	Phase     string `json:"phase"`
}

// Failure is the last failed step, if any.
type Failure struct {
	Signature string `json:"signature"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// RewindInfo names the leaf after a rewind.
type RewindInfo struct {
	To string `json:"to"`
}

// Handoff is a compaction handoff summary.
type Handoff struct {
	Summary string `json:"summary"`
}

// View is everything the resolver reads for one session. Entries are optional;
// the fields above are the extracted view the host already has.
type View struct {
	SessionID  string
	Cwd        string
	GitRoot    string
	IsSubagent bool
	Archived   bool
	Dismissed  bool
	Busy       bool
	Corrupt    bool
	UpdatedAt  time.Time

	Goal          *GoalRef
	Todos         []TodoItem
	Plan          *PlanState
	Handoff       *Handoff
	LastUser      string
	LastAssistant string
	LastFailure   *Failure
	Rewind        *RewindInfo
}

// State is the extracted continuation state.
type State struct {
	Objective   string
	Source      Source
	Todos       []TodoItem
	Goal        *GoalRef
	LastFailure *Failure
	Rewind      *RewindInfo
}

// Parts are the five fixed scoring factors.
type Parts struct {
	Objective    float64 `json:"objective"`
	Progress     float64 `json:"progress"`
	Recency      float64 `json:"recency"`
	Authority    float64 `json:"authority"`
	Interruption float64 `json:"interruption"`
}

// Candidate is one scored way to continue.
type Candidate struct {
	SessionID string   `json:"session_id"`
	Kind      Source   `json:"kind"`
	Objective string   `json:"objective"`
	Score     float64  `json:"score"`
	Parts     Parts    `json:"parts"`
	Reasons   []string `json:"reasons,omitempty"`
}

// Resolution is the deterministic answer for one session.
type Resolution struct {
	State      State
	Candidates []Candidate // best first
	Complete   bool
}

// Weights are fixed so scoring is reproducible across hosts.
var Weights = Parts{Objective: 0.35, Progress: 0.25, Recency: 0.20, Authority: 0.15, Interruption: 0.05}

func authority(s Source) float64 {
	switch s {
	case SourceGoal:
		return 1.0
	case SourceTodo:
		return 0.9
	case SourcePlan:
		return 0.8
	case SourceRequest:
		return 0.7
	case SourceFailure:
		return 0.6
	case SourceHandoff:
		return 0.5
	case SourceAssistant:
		return 0.4
	default:
		return 0.3
	}
}

func recency(updated, now time.Time) float64 {
	if updated.IsZero() {
		return 0.2
	}
	age := now.Sub(updated)
	switch {
	case age <= time.Hour:
		return 1.0
	case age >= 7*24*time.Hour:
		return 0.0
	default:
		return 1.0 - float64(age)/(float64(7*24*time.Hour))
	}
}

func progress(v View) float64 {
	if v.Goal != nil && v.Goal.Phase == "complete" {
		return 1.0
	}
	if v.Plan != nil && len(v.Plan.Steps) > 0 {
		done := 0
		for _, s := range v.Plan.Steps {
			if s.Done {
				done++
			}
		}
		return float64(done) / float64(len(v.Plan.Steps)) * 0.9
	}
	if len(v.Todos) > 0 {
		done := 0
		for _, t := range v.Todos {
			if t.Done {
				done++
			}
		}
		return float64(done) / float64(len(v.Todos)) * 0.9
	}
	if v.LastUser != "" {
		return 0.3
	}
	return 0.1
}

// Resolve extracts state by authority order and scores the candidates.
func Resolve(v View, now time.Time) (*Resolution, error) {
	if v.Busy {
		return nil, &wfcore.WFError{Code: wfcore.WF5402, Op: "session_busy", Msg: "session is busy"}
	}
	if v.Corrupt {
		return nil, &wfcore.WFError{Code: wfcore.WF5405, Op: "state_corrupt", Msg: "session state is unreadable"}
	}
	st := extract(v)
	res := &Resolution{State: st}
	res.Complete = complete(v)

	if st.Objective == "" {
		return res, noCandidate()
	}
	parts := Parts{
		Objective:    objectiveScore(st.Objective),
		Progress:     progress(v),
		Recency:      recency(v.UpdatedAt, now),
		Authority:    authority(st.Source),
		Interruption: 0,
	}
	if v.LastFailure != nil || v.Busy {
		parts.Interruption = 1
	}
	score := parts.Objective*Weights.Objective + parts.Progress*Weights.Progress +
		parts.Recency*Weights.Recency + parts.Authority*Weights.Authority +
		parts.Interruption*Weights.Interruption

	res.Candidates = append(res.Candidates, Candidate{
		SessionID: v.SessionID, Kind: st.Source, Objective: st.Objective,
		Score: round(score), Parts: parts, Reasons: reasons(v, st),
	})
	return res, nil
}

// extract applies the authority order goal > todo > plan > request > failure >
// handoff > assistant > rewind. A missing layer degrades to the next one.
func extract(v View) State {
	st := State{}
	if v.Goal != nil && v.Goal.Objective != "" && v.Goal.Phase != "complete" && v.Goal.Phase != "cleared" {
		st.Objective, st.Source, st.Goal = v.Goal.Objective, SourceGoal, v.Goal
		return st
	}
	if pending := pendingTodos(v.Todos); len(pending) > 0 {
		st.Objective, st.Source, st.Todos = pending[0].Text, SourceTodo, pending
		return st
	}
	if v.Plan != nil {
		var pending []TodoItem
		for _, s := range v.Plan.Steps {
			if !s.Done {
				pending = append(pending, s)
			}
		}
		if len(pending) > 0 {
			st.Objective, st.Source, st.Todos = pending[0].Text, SourcePlan, pending
			return st
		}
	}
	if v.LastUser != "" {
		st.Objective, st.Source = v.LastUser, SourceRequest
		return st
	}
	if v.LastFailure != nil {
		st.Objective, st.Source, st.LastFailure = v.LastFailure.Message, SourceFailure, v.LastFailure
		return st
	}
	if v.Handoff != nil && v.Handoff.Summary != "" {
		st.Objective, st.Source = v.Handoff.Summary, SourceHandoff
		return st
	}
	if v.LastAssistant != "" {
		st.Objective, st.Source = v.LastAssistant, SourceAssistant
		return st
	}
	if v.Rewind != nil {
		st.Objective, st.Source, st.Rewind = "resume after rewind", SourceRewind, v.Rewind
	}
	return st
}

func pendingTodos(in []TodoItem) []TodoItem {
	var out []TodoItem
	for _, t := range in {
		if !t.Done {
			out = append(out, t)
		}
	}
	return out
}

// complete requires structural evidence: a complete goal, all todos, or all
// plan steps. An assistant claiming "done" is not evidence.
func complete(v View) bool {
	if v.Goal != nil && v.Goal.Phase == "complete" {
		return true
	}
	if len(v.Todos) > 0 {
		for _, t := range v.Todos {
			if !t.Done {
				return false
			}
		}
		return true
	}
	if v.Plan != nil && len(v.Plan.Steps) > 0 {
		for _, s := range v.Plan.Steps {
			if !s.Done {
				return false
			}
		}
		return true
	}
	return false
}

func objectiveScore(s string) float64 {
	if s == "" {
		return 0
	}
	if s == "continue" || s == "keep going" {
		return 0.6
	}
	return 1.0
}

func reasons(v View, st State) []string {
	var out []string
	out = append(out, "source="+string(st.Source))
	if v.LastFailure != nil {
		out = append(out, "last failure is retryable")
	}
	if v.Plan != nil && !v.Plan.Approved {
		out = append(out, "plan is not approved")
	}
	if v.Rewind != nil {
		out = append(out, "leaf was rewound to "+v.Rewind.To)
	}
	return out
}

func round(f float64) float64 {
	return float64(int(f*1000+0.5)) / 1000
}

func noCandidate() error {
	return &wfcore.WFError{Code: wfcore.WF5401, Op: "no_candidate", Msg: "no continuable state found"}
}

// PrefixHash is the cache-prefix fingerprint. Dry-run proves the injected
// message leaves it unchanged.
func PrefixHash(system, tools []byte) string {
	sum := sha256.Sum256(append(append([]byte{}, system...), tools...))
	return hex.EncodeToString(sum[:])
}
