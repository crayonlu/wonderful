package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrewind"
	"github.com/crayonlu/wonderful/internal/wfsession"
)

// openRewind opens the shadow store and attaches the session.
func openRewind() (*wfrewind.Store, *wfdurable.Session, func(), error) {
	cfg, err := wfrewind.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		return nil, nil, nil, err
	}
	cfg.Session = os.Getenv("WF_SESSION_ID")
	if cfg.Session == "" {
		cfg.Session = "root"
	}
	workdir := os.Getenv("WF_WORKSPACE")
	if workdir == "" {
		workdir, _ = os.Getwd()
	}
	st, err := wfrewind.Open(cfg, workdir)
	if err != nil {
		return nil, nil, nil, err
	}
	settings, err := wfsession.LoadSettings()
	if err != nil {
		return nil, nil, nil, err
	}
	mgr, err := wfdurable.OpenManager(settings.Dir)
	if err != nil {
		return nil, nil, nil, err
	}
	sess, err := mgr.Open(settings.RootID)
	if err != nil {
		mgr.Close()
		return nil, nil, nil, err
	}
	st.AttachSession(sess, wfdurable.RootConversationID)
	cleanup := func() { mgr.Close() }
	return st, sess, cleanup, nil
}

func runRewind(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, `wf rewind — restore files and/or conversation to a checkpoint

Usage:
  wf rewind list [--json]
  wf rewind to <user-entry-id> [--files|--conversation|--both] [--force] [--json]
  wf rewind undo
`)
		return 2
	}
	st, _, cleanup, err := openRewind()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer cleanup()
	ctx := context.Background()

	switch args[0] {
	case "list":
		cps := st.Checkpoints()
		if len(args) > 1 && args[1] == "--json" {
			b, _ := json.Marshal(cps)
			fmt.Fprintln(stdout, string(b))
			return 0
		}
		for _, cp := range cps {
			fmt.Fprintf(stdout, "%d\t%s\t%s\n", cp.UserEntryID, cp.Commit[:12], cp.TS.Format("2006-01-02T15:04:05Z"))
		}
		return 0
	case "to":
		return rewindTo(ctx, st, args[1:], stdout, stderr)
	case "undo":
		if err := st.UndoRestore(ctx); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "restored the pre-rewind state")
		return 0
	default:
		fmt.Fprintf(stderr, "wf rewind: unknown subcommand %q\n", args[0])
		return 2
	}
}

func rewindTo(ctx context.Context, st *wfrewind.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "wf rewind to: user entry id is required")
		return 2
	}
	id, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil {
		fmt.Fprintf(stderr, "wf rewind to: invalid id %q\n", args[0])
		return 2
	}
	scope := wfrewind.ScopeBoth
	force, jsonOut := false, false
	for _, a := range args[1:] {
		switch a {
		case "--files":
			scope = wfrewind.ScopeFiles
		case "--conversation":
			scope = wfrewind.ScopeConversation
		case "--both":
			scope = wfrewind.ScopeBoth
		case "--force":
			force = true
		case "--json":
			jsonOut = true
		}
	}
	disclosures, err := st.Restore(ctx, wfrewind.RestoreRequest{To: id, Scope: scope, Force: force})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOut {
		b, _ := json.Marshal(disclosures)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "rewound to %d (%s)\n", id, scope)
	for _, d := range disclosures {
		fmt.Fprintf(stdout, "%s: %s (%s)\n", d.Line, d.Kind, d.Detail)
	}
	return 0
}
