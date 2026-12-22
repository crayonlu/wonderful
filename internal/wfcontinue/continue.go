package wfcontinue

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Message renders the single user message a continuation injects.
func Message(st State) string {
	var b strings.Builder
	b.WriteString("Continue the unfinished task.\n\nObjective: ")
	b.WriteString(st.Objective)
	b.WriteString("\nSource: ")
	b.WriteString(string(st.Source))
	if len(st.Todos) > 0 {
		b.WriteString("\nPending:\n")
		for _, t := range st.Todos {
			b.WriteString("- ")
			b.WriteString(t.Text)
			b.WriteString("\n")
		}
	}
	if st.LastFailure != nil {
		b.WriteString("\nLast failure: ")
		b.WriteString(st.LastFailure.Message)
		b.WriteString("\n")
	}
	b.WriteString("\nDo not repeat work already completed. If the task is finished, say so with evidence.")
	return b.String()
}

// Preview is a dry run: no session write, no model call.
type Preview struct {
	Message      string
	PrefixBefore string
	PrefixAfter  string
	Resolution   *Resolution
}

// DryRun resolves and renders without mutating anything.
func DryRun(v View, now time.Time, system, tools []byte) (*Preview, error) {
	res, err := Resolve(v, now)
	if err != nil {
		return nil, err
	}
	return &Preview{
		Message:      Message(res.State),
		PrefixBefore: PrefixHash(system, tools),
		PrefixAfter:  PrefixHash(system, tools),
		Resolution:   res,
	}, nil
}

// AutoStop is why a bounded continuation loop ended.
type AutoStop string

const (
	StopComplete        AutoStop = "complete"
	StopMaxTurns        AutoStop = "max_turns"
	StopNoProgress      AutoStop = "no_progress"
	StopAskedUser       AutoStop = "asked_user"
	StopRepeatedFailure AutoStop = "repeated_failure"
	StopCompaction      AutoStop = "compaction_limit"
	StopBudget          AutoStop = "budget"
	StopError           AutoStop = "error"
)

// AutoOptions bounds the loop.
type AutoOptions struct {
	MaxTurns       int
	NoProgress     int
	MaxCompactions int
	TokenBudget    int
}

func (o AutoOptions) withDefaults() AutoOptions {
	if o.MaxTurns <= 0 {
		o.MaxTurns = 5
	}
	if o.MaxTurns > 20 {
		o.MaxTurns = 20
	}
	if o.NoProgress <= 0 {
		o.NoProgress = 2
	}
	if o.MaxCompactions <= 0 {
		o.MaxCompactions = 2
	}
	return o
}

// StepResult is one auto turn's observable outcome.
type StepResult struct {
	ProgressHash string
	AskedUser    bool
	FailureSig   string
	Compacted    bool
	Tokens       int
	Done         bool
}

// AutoOutcome reports where the loop stopped.
type AutoOutcome struct {
	Turns  int
	Stop   AutoStop
	Reason string
}

// Auto runs bounded turns. The caller supplies the turn function, so the loop
// is testable without a provider.
func Auto(ctx context.Context, opts AutoOptions, run func(context.Context) (StepResult, error)) (AutoOutcome, error) {
	opts = opts.withDefaults()
	out := AutoOutcome{}
	lastHash := ""
	sameHash := 0
	lastFailure := ""
	sameFailure := 0
	compactions := 0
	tokens := 0
	for out.Turns < opts.MaxTurns {
		if err := ctx.Err(); err != nil {
			out.Stop = StopError
			return out, err
		}
		step, err := run(ctx)
		out.Turns++
		if err != nil {
			out.Stop = StopError
			return out, err
		}
		tokens += step.Tokens
		if step.Done {
			out.Stop = StopComplete
			return out, nil
		}
		if step.AskedUser {
			out.Stop = StopAskedUser
			return out, nil
		}
		if step.FailureSig != "" {
			if step.FailureSig == lastFailure {
				sameFailure++
			} else {
				lastFailure, sameFailure = step.FailureSig, 1
			}
			if sameFailure >= 2 {
				out.Stop = StopRepeatedFailure
				out.Reason = step.FailureSig
				return out, nil
			}
		}
		if step.Compacted {
			compactions++
			if compactions >= opts.MaxCompactions {
				out.Stop = StopCompaction
				return out, nil
			}
		}
		if opts.TokenBudget > 0 && tokens >= opts.TokenBudget {
			out.Stop = StopBudget
			return out, nil
		}
		if step.ProgressHash != "" && step.ProgressHash == lastHash {
			sameHash++
			if sameHash >= opts.NoProgress-1 {
				out.Stop = StopNoProgress
				return out, nil
			}
		} else {
			sameHash = 0
		}
		lastHash = step.ProgressHash
	}
	out.Stop = StopMaxTurns
	return out, nil
}

// SelectOptions controls cross-session candidate choice.
type SelectOptions struct {
	Window   time.Duration
	AutoPick float64
	Gap      float64
}

func (o SelectOptions) withDefaults() SelectOptions {
	if o.Window <= 0 {
		o.Window = 7 * 24 * time.Hour
	}
	if o.AutoPick <= 0 {
		o.AutoPick = 0.65
	}
	if o.Gap <= 0 {
		o.Gap = 0.15
	}
	return o
}

// Select picks a session to continue from, matching cwd first and git root
// second. It is deterministic and model-free.
func Select(views []View, wantCwd, wantRoot string, now time.Time, opts SelectOptions) (Candidate, []Candidate, error) {
	opts = opts.withDefaults()
	wantCwd = filepath.Clean(wantCwd)
	wantRoot = filepath.Clean(wantRoot)
	var cands []Candidate
	for _, v := range views {
		if v.IsSubagent || v.Archived || v.Dismissed || v.Busy {
			continue
		}
		if now.Sub(v.UpdatedAt) > opts.Window {
			continue
		}
		if !samePlace(v, wantCwd, wantRoot) {
			continue
		}
		res, err := Resolve(v, now)
		if err != nil || res.Complete || len(res.Candidates) == 0 {
			continue
		}
		cands = append(cands, res.Candidates...)
	}
	if len(cands) == 0 {
		return Candidate{}, nil, &wfcore.WFError{Code: wfcore.WF5401, Op: "no_candidate",
			Msg: "no continuable session in the workspace"}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].Score == cands[j].Score {
			return cands[i].SessionID < cands[j].SessionID
		}
		return cands[i].Score > cands[j].Score
	})
	top := cands[0]
	if len(cands) == 1 && top.Score >= opts.AutoPick {
		return top, cands, nil
	}
	if len(cands) > 1 && top.Score >= 0.60 && top.Score-cands[1].Score >= opts.Gap {
		return top, cands, nil
	}
	return top, cands, &wfcore.WFError{Code: wfcore.WF5403, Op: "ambiguous",
		Msg: fmt.Sprintf("ambiguous continuation candidates; pick one (top %.2f)", top.Score)}
}

func samePlace(v View, cwd, root string) bool {
	if cwd != "" && filepath.Clean(v.Cwd) == cwd {
		return true
	}
	return root != "" && filepath.Clean(v.GitRoot) == root
}

// RequestSnapshot is the last provider request plus why it may be resent.
type RequestSnapshot struct {
	Digest            string
	Body              []byte
	Retryable         bool
	CommittedProgress bool
}

// ResumeLastRequest decides whether the last request can be redelivered
// verbatim. It returns the exact snapshot body; the caller sends it without
// appending any message.
func ResumeLastRequest(snap *RequestSnapshot, rebuild func() (string, []byte, error)) (*RequestSnapshot, error) {
	if snap == nil || snap.CommittedProgress || !snap.Retryable {
		return nil, &wfcore.WFError{Code: wfcore.WF5407, Op: "no_resend",
			Msg: "no resendable request: progress committed or the failure is not retryable"}
	}
	digest, body, err := rebuild()
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF5407, Op: "no_resend", Msg: err.Error()}
	}
	if digest != snap.Digest || !bytes.Equal(body, snap.Body) {
		return nil, &wfcore.WFError{Code: wfcore.WF5407, Op: "no_resend",
			Msg: "rebuilt request does not match the recorded snapshot"}
	}
	return &RequestSnapshot{Digest: digest, Body: append([]byte(nil), body...), Retryable: true}, nil
}

// Locker prevents two continuations from running on one session.
type Locker struct {
	mu     sync.Mutex
	active map[string]bool
}

// NewLocker builds an empty continuation lock.
func NewLocker() *Locker { return &Locker{active: map[string]bool{}} }

// Begin claims a session; a second concurrent claim is WF5404.
func (l *Locker) Begin(session string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[session] {
		return &wfcore.WFError{Code: wfcore.WF5404, Op: "already_continuing",
			Msg: "session " + session + " is already continuing"}
	}
	l.active[session] = true
	return nil
}

// End releases the claim.
func (l *Locker) End(session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.active, session)
}
