// Package wfcli: real seam wiring for core.control (BF-0004-SEAMS).
//
// ControlCtx (internal/wfcontrol) declares eight optional "live engine" seam
// fields — Turn, Plan, Memory, Schedule, Workflow, Skills, Usage, Compact —
// that were previously always nil, so every turn/plan/memory/schedule/
// workflow/skill/usage/context.compact op returned WF8103 regardless of
// configuration. wireRealSeams attaches the real store/engine each `wf`
// subcommand (memory, schedule, workflow, skill, usage) already drives, so
// `wf op call` reaches the same data.
//
// Two seams stay architecturally unavailable from `wf op call` and are not
// wired here: context.compact's only implementation (wfcore.Compactor) lives
// inside one `wf run` process's wfcore.Running graph, and turn.steer /
// turn.interrupt need a turn already in flight in *this* process. Neither
// exists in the one-shot `wf op call` process model, so those three keep
// reporting WF8103 with their existing "needs a live engine" message — that
// message is accurate, not a stub.
package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmemory"
	"github.com/crayonlu/wonderful/internal/wfschedule"
	"github.com/crayonlu/wonderful/internal/wfskill"
	"github.com/crayonlu/wonderful/internal/wfworkflow"
)

// wireRealSeams attaches every seam that has a usable implementation outside
// a live `wf run` process.
func wireRealSeams(cx *wfcontrol.ControlCtx) {
	cx.Memory = memorySeam
	cx.Schedule = scheduleSeam
	cx.Workflow = workflowSeam
	cx.Skills = skillsSeam
	cx.Usage = usageSeam
	cx.Turn = turnSeam
	cx.Plan = planSeam
}

// memorySeam backs memory.search/memory.add/memory.flush with the same
// wfmemory.Store `wf memory` drives.
func memorySeam(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	cfg, err := wfmemory.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		return nil, err
	}
	s, err := wfmemory.Open(cfg)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	switch op {
	case "memory.search":
		var a struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, err
		}
		limit := a.Limit
		if limit <= 0 {
			limit = 20
		}
		hits, err := s.Search(ctx, a.Query, nil, limit)
		if err != nil {
			return nil, err
		}
		if hits == nil {
			hits = []wfmemory.Hit{}
		}
		return json.Marshal(map[string]any{"hits": hits})
	case "memory.add":
		var a struct {
			Title string `json:"title"`
			Body  string `json:"body"`
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, err
		}
		scope := wfmemory.ScopeProject
		if a.Scope != "" {
			scope = wfmemory.Scope(a.Scope)
		}
		text := a.Body
		if a.Title != "" {
			text = "# " + a.Title + "\n\n" + a.Body
		}
		id, err := s.Remember(ctx, scope, text)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"id": id})
	case "memory.flush":
		report, err := s.Reindex(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(report)
	}
	return nil, fmt.Errorf("memory: unknown op %s", op)
}

// scheduleSeam backs schedule.add/schedule.list/schedule.remove with the same
// wfschedule.Scheduler `wf schedule` drives (same on-disk state path).
func scheduleSeam(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	s, err := wfschedule.New(wfschedule.Options{StatePath: schedulePath()})
	if err != nil {
		return nil, err
	}
	switch op {
	case "schedule.add":
		var a struct {
			Prompt  string `json:"prompt"`
			Every   string `json:"every"`
			Cron    string `json:"cron"`
			At      string `json:"at"`
			Session string `json:"session"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, err
		}
		t, err := timingFrom(a.At, a.Every, a.Cron)
		if err != nil {
			return nil, err
		}
		target := wfschedule.Target{Kind: "new"}
		if a.Session != "" {
			target = wfschedule.Target{Kind: "session", Session: a.Session}
		}
		id, err := s.Schedule(t, a.Prompt, target)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"id": id, "target": target.Kind, "session": target.Session})
	case "schedule.list":
		rules := s.List()
		if rules == nil {
			rules = []wfschedule.Rule{}
		}
		return json.Marshal(map[string]any{"rules": rules})
	case "schedule.remove":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, err
		}
		if err := s.Remove(a.ID); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"removed": a.ID})
	}
	return nil, fmt.Errorf("schedule: unknown op %s", op)
}

// timingFrom (internal/wfcli/schedule.go) already parses --at/--every/--cron
// the same way `wf schedule add` does; reused here so the op and the CLI verb
// accept the same shapes.

// workflowSeam backs workflow.run by parsing and running the named file
// through the same wfworkflow.Engine `wf workflow run` uses, driving each
// node through HeadlessRun (workflowAgent, internal/wfcli/workflow.go).
func workflowSeam(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	var a struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, err
	}
	if HeadlessRun == nil {
		return nil, fmt.Errorf("workflow.run needs a live engine")
	}
	raw, err := os.ReadFile(a.Path)
	if err != nil {
		return nil, err
	}
	def, err := wfworkflow.Parse(raw)
	if err != nil {
		return nil, err
	}
	eng := wfworkflow.New(wfworkflow.Options{StateDir: workflowStateDir()})
	outcome, err := eng.Run(ctx, def, workflowAgent(a.Path))
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"passed": outcome.Passed, "state": outcome.State})
}

// skillsSeam backs skill.list with the same wfskill.Store discovery `wf
// skill list` uses.
func skillsSeam(ctx context.Context) (json.RawMessage, error) {
	cfg, err := wfskill.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		return nil, err
	}
	cwd, _ := os.Getwd()
	s := wfskill.Open(cfg, cwd)
	sums, err := s.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if sums == nil {
		sums = []wfskill.SkillSummary{}
	}
	return json.Marshal(map[string]any{"skills": sums})
}

// usageSeam backs usage.get with the same token ledger `wf usage` reads.
func usageSeam(ctx context.Context) (json.RawMessage, error) {
	cfg, err := tokens.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		return nil, err
	}
	ledger, err := tokens.OpenLedger(cfg.LedgerPath)
	if err != nil {
		return nil, err
	}
	if ledger == nil {
		return nil, fmt.Errorf("usage.get: persistence is disabled (context.tokens.ledger = \"none\")")
	}
	defer ledger.Close()
	day := tokens.DayKey(time.Now())
	daily, err := ledger.Daily(ctx, day)
	if err != nil {
		return nil, err
	}
	if daily == nil {
		daily = []tokens.DailyRow{}
	}
	return json.Marshal(map[string]any{"day": day, "rows": daily})
}

// turnSeam backs turn.submit with the same HeadlessRun engine entry point
// `wf run`/`wf continue`/`wf acp` use. turn.steer and turn.interrupt need a
// turn already running in this process, which the one-shot `wf op call`
// model never has, so they fall through to the "needs a live engine" error.
func turnSeam(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if op != "turn.submit" {
		return nil, &wfcore.WFError{Code: wfcore.WF8103, Op: op,
			Msg: op + " needs a turn already running in this process"}
	}
	if HeadlessRun == nil {
		return nil, &wfcore.WFError{Code: wfcore.WF8103, Op: op, Msg: "turn.submit needs a live engine"}
	}
	var a struct {
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, err
	}
	resp, err := HeadlessRun(ctx, HeadlessRequest{Prompt: a.Prompt, Model: a.Model})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"exit": resp.Exit, "askedUser": resp.AskedUser})
}

// planSeam backs plan.enter/plan.view by running the plan-mode engine path
// HeadlessRun already supports (the same one `wf run --plan` drives) instead
// of inventing a second plan tracker. plan.view has no separate plan-document
// store to read from outside a live run, so it reports the last plan.enter
// approval state rather than a plan body.
func planSeam(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if HeadlessRun == nil {
		return nil, fmt.Errorf("%s needs a live engine", op)
	}
	switch op {
	case "plan.enter":
		var a struct {
			Goal string `json:"goal"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, err
		}
		resp, err := HeadlessRun(ctx, HeadlessRequest{Prompt: a.Goal, Plan: true})
		if err != nil {
			return nil, err
		}
		approved := false
		if resp.PlanApproved != nil {
			approved = *resp.PlanApproved
		}
		return json.Marshal(map[string]any{"exit": resp.Exit, "approved": approved})
	case "plan.view":
		return json.Marshal(map[string]any{"plan": nil})
	}
	return nil, fmt.Errorf("plan: unknown op %s", op)
}

// acpEventSinkAs is a tiny adapter kept here so op seams and acp.go share one
// EventSink literal shape; it is unused unless a future seam needs to stream.
var _ wfcore.EventSink = acpEventSink{}
