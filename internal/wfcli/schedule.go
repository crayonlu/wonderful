package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfschedule"
)

func schedulePath() string {
	if p := os.Getenv("WF_SCHEDULE_PATH"); p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".wonderful", "schedule.json")
	}
	return ""
}

// runSchedule implements `wf schedule add|list|remove|tick`.
func runSchedule(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return schedErr(stderr, "usage: wf schedule add|list|remove <id>|tick")
	}
	cmd := args[0]
	var prompt, session, cronExpr, every, at string
	jsonOut := false
	interval, maxTicks := 0, 0
	var pos []string
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--prompt" && i+1 < len(args):
			prompt = args[i+1]
			i++
		case args[i] == "--session" && i+1 < len(args):
			session = args[i+1]
			i++
		case args[i] == "--every" && i+1 < len(args):
			every = args[i+1]
			i++
		case args[i] == "--cron" && i+1 < len(args):
			cronExpr = args[i+1]
			i++
		case args[i] == "--at" && i+1 < len(args):
			at = args[i+1]
			i++
		case args[i] == "--interval" && i+1 < len(args):
			interval, _ = strconv.Atoi(strings.TrimSuffix(args[i+1], "s"))
			i++
		case args[i] == "--max-ticks" && i+1 < len(args):
			maxTicks, _ = strconv.Atoi(args[i+1])
			i++
		case args[i] == "--json":
			jsonOut = true
		case !strings.HasPrefix(args[i], "-"):
			pos = append(pos, args[i])
		default:
			return schedErr(stderr, "unknown flag "+args[i])
		}
	}

	s, err := wfschedule.New(wfschedule.Options{StatePath: schedulePath()})
	if err != nil {
		fmt.Fprintf(stderr, "wf: schedule: %v\n", err)
		return 1
	}
	ctx := context.Background()
	switch cmd {
	case "add":
		t, err := timingFrom(at, every, cronExpr)
		if err != nil {
			fmt.Fprintf(stderr, "wf: schedule: %v\n", err)
			return 1
		}
		target := wfschedule.Target{Kind: "new"}
		if session != "" {
			target = wfschedule.Target{Kind: "session", Session: session}
		}
		id, err := s.Schedule(t, prompt, target)
		if err != nil {
			fmt.Fprintf(stderr, "wf: schedule: %v\n", err)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{"id": id, "target": target.Kind, "session": target.Session})
		} else {
			fmt.Fprintf(stdout, "scheduled %s\n", id)
		}
		return 0
	case "remove":
		if len(pos) < 1 {
			return schedErr(stderr, "usage: wf schedule remove <id>")
		}
		if err := s.Remove(pos[0]); err != nil {
			fmt.Fprintf(stderr, "wf: schedule: %v\n", err)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{"removed": pos[0]})
		} else {
			fmt.Fprintf(stdout, "removed %s\n", pos[0])
		}
		return 0
	case "list":
		rules := s.List()
		if jsonOut {
			writeJSON(stdout, map[string]any{"rules": rules})
			return 0
		}
		for _, r := range rules {
			fmt.Fprintf(stdout, "%s  next=%s  target=%s  %s\n", r.ID,
				time.Unix(r.NextAt, 0).UTC().Format(time.RFC3339), r.Target.Kind, r.Prompt)
		}
		return 0
	case "tick":
		return runTick(ctx, s, interval, maxTicks, jsonOut, stdout, stderr)
	default:
		return schedErr(stderr, "unknown schedule command "+cmd)
	}
}

func timingFrom(at, every, cronExpr string) (wfschedule.Timing, error) {
	switch {
	case every != "":
		d, err := time.ParseDuration(every)
		if err != nil {
			return wfschedule.Timing{}, err
		}
		return wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: int64(d.Seconds())}, nil
	case cronExpr != "":
		return wfschedule.Timing{Kind: wfschedule.TimingCron, Expr: cronExpr}, nil
	case at != "":
		ts, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return wfschedule.Timing{}, err
		}
		return wfschedule.Timing{Kind: wfschedule.TimingAt, At: ts}, nil
	default:
		return wfschedule.Timing{}, fmt.Errorf("one of --at/--every/--cron is required")
	}
}

func runTick(ctx context.Context, s *wfschedule.Scheduler, interval, maxTicks int, jsonOut bool, stdout, stderr io.Writer) int {
	deliver := func(ctx context.Context, r wfschedule.Rule) error {
		if HeadlessRun == nil {
			return nil
		}
		_, err := HeadlessRun(ctx, HeadlessRequest{
			Prompt: r.Prompt, SessionID: r.Target.Session,
		})
		return err
	}
	ticks, total := 0, 0
	for {
		n, err := s.DeliverDue(ctx, time.Now(), deliver)
		if err != nil {
			fmt.Fprintf(stderr, "wf: schedule tick: %v\n", err)
			return 1
		}
		total += n
		ticks++
		if interval <= 0 || (maxTicks > 0 && ticks >= maxTicks) {
			break
		}
		select {
		case <-ctx.Done():
			break
		case <-time.After(time.Duration(interval) * time.Second):
		}
	}
	if jsonOut {
		writeJSON(stdout, map[string]any{"ticks": ticks, "delivered": total})
	} else {
		fmt.Fprintf(stdout, "ticks=%d delivered=%d\n", ticks, total)
	}
	return 0
}

func schedErr(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: schedule: %s\n", msg)
	return 2
}

var _ = json.Marshal
