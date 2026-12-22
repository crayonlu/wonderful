package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfsession"
)

// runContinue implements `wf continue`: host-side state resolution, dry-run,
// explain, cross-session selection and a bounded auto loop.
func runContinue(args []string, stdout, stderr io.Writer) int {
	var sessionID, from, instructions string
	auto, dryRun, explain, jsonOut, list, resend := false, false, false, false, false, false
	maxTurns, pick := 0, 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--session-id" && i+1 < len(args):
			sessionID = args[i+1]
			i++
		case a == "--from" && i+1 < len(args):
			from = args[i+1]
			i++
		case a == "--max-turns" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n <= 0 {
				return continueErr(stderr, "--max-turns needs a positive number")
			}
			maxTurns = n
			i++
		case a == "--pick" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n <= 0 {
				return continueErr(stderr, "--pick needs a positive number")
			}
			pick = n
			i++
		case a == "--auto":
			auto = true
		case a == "--resend":
			resend = true
		case a == "--dry-run":
			dryRun = true
		case a == "--explain":
			explain = true
		case a == "--json":
			jsonOut = true
		case a == "--list":
			list = true
		case a == "--force":
			// Accepted for parity; the resolver is read-only until injection.
		case a == "help" || a == "--help" || a == "-h":
			fmt.Fprintln(stdout, "usage: wf continue [--session-id ID] [--from ID] [--list] [--pick N] [--auto] [--max-turns N] [--dry-run] [--explain] [--json] [instructions]")
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				return continueErr(stderr, "unknown flag "+a)
			}
			if instructions != "" {
				instructions += " "
			}
			instructions += a
		}
	}

	dir := os.Getenv("WF_SESSION_DIR")
	if dir == "" {
		dir = wfsession.DefaultSessionDir()
	}
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		fmt.Fprintf(stderr, "wf: continue: %v\n", err)
		return 1
	}
	defer mgr.Close()

	ctx := context.Background()
	if list {
		return listCandidates(ctx, mgr, dir, jsonOut, stdout, stderr)
	}

	id := from
	if id == "" {
		id = sessionID
	}
	if id == "" {
		id, err = newestSession(mgr)
		if err != nil {
			fmt.Fprintf(stderr, "wf: continue: %v\n", err)
			return 1
		}
	}
	sess, err := mgr.Open(id)
	if err != nil {
		fmt.Fprintf(stderr, "wf: continue: %v\n", err)
		return 1
	}
	conv := wfdurable.RootConversationID
	if resend {
		if HeadlessRun == nil {
			fmt.Fprintln(stderr, "wf: continue: no headless runner configured")
			return 1
		}
		resp, rerr := HeadlessRun(ctx, HeadlessRequest{SessionID: id, Resend: true})
		if rerr != nil {
			fmt.Fprintf(stderr, "wf: continue: %v\n", rerr)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{"session_id": id, "resent": true, "exit": resp.Exit, "usage": resp.Usage})
		} else {
			fmt.Fprintf(stdout, "resent the last request for session %s (exit %s)\n", id, resp.Exit)
		}
		return 0
	}
	view, err := wfcontinue.ViewFromSession(sess, conv, id)
	if err != nil {
		fmt.Fprintf(stderr, "wf: continue: %v\n", err)
		return 1
	}
	res, err := wfcontinue.Resolve(view, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "wf: continue: %v\n", err)
		return 1
	}
	if pick > 0 && pick <= len(res.Candidates) {
		res.Candidates[0] = res.Candidates[pick-1]
	}
	msg := wfcontinue.Message(res.State)
	if instructions != "" {
		msg += "\n\nAdditional instructions: " + instructions
	}

	if explain {
		printExplain(stdout, res)
	}
	if res.Complete {
		if jsonOut {
			writeJSON(stdout, map[string]any{"session_id": id, "complete": true, "candidates": res.Candidates})
		} else {
			fmt.Fprintf(stdout, "session %s has no unfinished work\n", id)
		}
		return 0
	}
	if dryRun {
		agent := sess.Agent(conv)
		p, perr := wfcontinue.DryRun(view, time.Now(), []byte(agent.PrefixHash), nil)
		if perr != nil {
			fmt.Fprintf(stderr, "wf: continue: %v\n", perr)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{
				"session_id": id, "message": p.Message, "dry_run": true,
				"prefix_before": p.PrefixBefore, "prefix_after": p.PrefixAfter,
				"candidates": res.Candidates,
			})
		} else {
			fmt.Fprintf(stdout, "session: %s\nprefix: %s (unchanged)\n\n%s\n", id, p.PrefixBefore, p.Message)
		}
		return 0
	}
	if !auto {
		if err := wfcontinue.Inject(ctx, sess, conv, msg); err != nil {
			fmt.Fprintf(stderr, "wf: continue: %v\n", err)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{"session_id": id, "injected": true, "message": msg})
		} else {
			fmt.Fprintf(stdout, "continued session %s\n", id)
		}
		return 0
	}
	if HeadlessRun == nil {
		fmt.Fprintln(stderr, "wf: continue: no headless runner configured")
		return 1
	}
	out, aerr := continueAuto(ctx, mgr, id, msg, maxTurns)
	if aerr != nil {
		fmt.Fprintf(stderr, "wf: continue: %v\n", aerr)
		return 1
	}
	if jsonOut {
		writeJSON(stdout, map[string]any{"session_id": id, "auto": out, "injected": true})
	} else {
		fmt.Fprintf(stdout, "continued session %s: stop=%s turns=%d\n", id, out.Stop, out.Turns)
	}
	return 0
}

func continueAuto(ctx context.Context, mgr *wfdurable.Manager, id, first string, maxTurns int) (wfcontinue.AutoOutcome, error) {
	prompt := first
	turn := 0
	return wfcontinue.Auto(ctx, wfcontinue.AutoOptions{MaxTurns: maxTurns},
		func(ctx context.Context) (wfcontinue.StepResult, error) {
			turn++
			resp, err := HeadlessRun(ctx, HeadlessRequest{Prompt: prompt, SessionID: id})
			if err != nil {
				return wfcontinue.StepResult{}, err
			}
			prompt = "Continue."
			sess, err := mgr.Open(id)
			if err != nil {
				return wfcontinue.StepResult{}, err
			}
			view, err := wfcontinue.ViewFromSession(sess, wfdurable.RootConversationID, id)
			if err != nil {
				return wfcontinue.StepResult{}, err
			}
			res, err := wfcontinue.Resolve(view, time.Now())
			if err != nil {
				// No candidate means the work is finished.
				return wfcontinue.StepResult{Done: true}, nil
			}
			entries := sess.Entries(wfdurable.RootConversationID)
			hash := fmt.Sprintf("%d:%d:%d", len(entries), lastSeq(entries), doneTodos(view))
			return wfcontinue.StepResult{
				ProgressHash: hash,
				Done:         res.Complete,
				AskedUser:    resp.AskedUser,
				Tokens:       resp.Usage.InputTokens + resp.Usage.OutputTokens,
			}, nil
		})
}

func listCandidates(ctx context.Context, mgr *wfdurable.Manager, dir string, jsonOut bool, stdout, stderr io.Writer) int {
	ids, err := mgr.List()
	if err != nil {
		fmt.Fprintf(stderr, "wf: continue: %v\n", err)
		return 1
	}
	cwd, _ := os.Getwd()
	var views []wfcontinue.View
	for _, id := range ids {
		sess, err := mgr.Open(id)
		if err != nil {
			continue
		}
		v, err := wfcontinue.ViewFromSession(sess, wfdurable.RootConversationID, id)
		if err != nil {
			continue
		}
		views = append(views, v)
	}
	_, cands, serr := wfcontinue.Select(views, cwd, "", time.Now(), wfcontinue.SelectOptions{})
	if serr != nil && len(cands) == 0 {
		fmt.Fprintf(stderr, "wf: continue: %v\n", serr)
		return 1
	}
	if jsonOut {
		writeJSON(stdout, map[string]any{"candidates": cands})
		return 0
	}
	for i, c := range cands {
		if i >= 5 {
			break
		}
		fmt.Fprintf(stdout, "%d. %s  %.3f  %s  %s\n", i+1, c.SessionID, c.Score, c.Kind, c.Objective)
	}
	return 0
}

func newestSession(mgr *wfdurable.Manager) (string, error) {
	ids, err := mgr.List()
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "", &wfcore.WFError{Code: wfcore.WF5401, Op: "no_candidate", Msg: "no sessions"}
	}
	sort.Strings(ids)
	best, bestAt := "", time.Time{}
	for _, id := range ids {
		sess, err := mgr.Open(id)
		if err != nil {
			continue
		}
		if at := sess.LastUsed(); at.After(bestAt) {
			best, bestAt = id, at
		}
	}
	if best == "" {
		return "", &wfcore.WFError{Code: wfcore.WF5401, Op: "no_candidate", Msg: "no readable sessions"}
	}
	return best, nil
}

func lastSeq(entries []wfdurable.Entry) wfdurable.Seq {
	if len(entries) == 0 {
		return 0
	}
	return entries[len(entries)-1].Seq
}

func doneTodos(v wfcontinue.View) int {
	n := 0
	for _, t := range v.Todos {
		if t.Done {
			n++
		}
	}
	return n
}

func printExplain(w io.Writer, res *wfcontinue.Resolution) {
	for _, c := range res.Candidates {
		fmt.Fprintf(w, "candidate %s kind=%s score=%.3f\n", c.SessionID, c.Kind, c.Score)
		fmt.Fprintf(w, "  objective=%.3f progress=%.3f recency=%.3f authority=%.3f interruption=%.3f\n",
			c.Parts.Objective, c.Parts.Progress, c.Parts.Recency, c.Parts.Authority, c.Parts.Interruption)
		for _, r := range c.Reasons {
			fmt.Fprintf(w, "  - %s\n", r)
		}
	}
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func continueErr(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: continue: %s\n", msg)
	return 2
}
