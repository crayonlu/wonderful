package server_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/roster"
)

func TestSessionArchiveKeepsHistoryAndUnarchivesOnResume(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("reply", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	c.mustCall("_com.wonderful/roster/subscribe", map[string]any{})
	sid := h.newSession(c, "archive-me-session")
	waitActivity(t, h, sid, "idle", 5*time.Second)

	c.mustCall("_com.wonderful/workspace/archive", map[string]any{"sessionId": sid, "archived": true})

	list := decode[struct {
		Entries []roster.RosterEntry `json:"entries"`
	}](t, c.mustCall("_com.wonderful/roster/list", map[string]any{}))
	foundArchived := false
	savedCwd := ""
	for _, e := range list.Entries {
		if e.SessionID == sid {
			foundArchived = e.Archived
			savedCwd = e.Cwd
		}
	}
	if !foundArchived {
		t.Fatalf("archived session not marked archived in roster (must stay findable for /resume)")
	}

	if _, err := os.Stat(filepath.Join(h.sessions, sid+".db")); err != nil {
		t.Fatalf("archive deleted session .db file on disk: %v", err)
	}

	sl := decode[struct {
		Sessions []map[string]any `json:"sessions"`
	}](t, c.mustCall("session/list", map[string]any{}))
	sawListArchived := false
	for _, m := range sl.Sessions {
		if m["sessionId"] == sid && m["archived"] == true {
			sawListArchived = true
		}
	}
	if !sawListArchived {
		t.Fatalf("session/list missing archived=true for archived session: %v", sl.Sessions)
	}

	c.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": savedCwd})
	e, ok := findRosterEntry(t, h.srv, sid)
	if !ok || e.Archived {
		t.Fatalf("session/load did not clear archive flag: ok=%v entry=%+v", ok, e)
	}
}
