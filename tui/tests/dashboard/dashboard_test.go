package dashboard_test

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func rr(sid, activity string, lastMS int64) reducer.RosterRow {
	return reducer.RosterRow{
		SessionID: sid, Title: "session " + sid, Cwd: "/ws/" + sid,
		Activity: activity, Resident: true, LastChangeUnixMS: lastMS, Origin: "local",
	}
}

func rosterSlice(m map[string]reducer.RosterRow) []reducer.RosterRow {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]reducer.RosterRow, 0, len(ids))
	for _, id := range ids {
		out = append(out, m[id])
	}
	return out
}

func entryIDs(rows []dashboard.Row) []string {
	var out []string
	for _, r := range rows {
		if r.Kind == dashboard.RowEntry {
			out = append(out, r.SessionID)
		}
	}
	return out
}

func headerOrder(rows []dashboard.Row) []string {
	var out []string
	for _, r := range rows {
		if r.Kind == dashboard.RowSectionHeader {
			out = append(out, r.Group)
		}
	}
	return out
}

func TestBuildDashboardRowsGroupingOrderAndPinnedFirst(t *testing.T) {
	now := int64(10_000_000)
	roster := []reducer.RosterRow{
		rr("n1", "needs_input", 1000),
		rr("w1", "working", 2000),
		rr("i1", "idle", 3000),
		rr("x1", "inactive", 4000),
		rr("c1", "completed", 5000),
		rr("f1", "failed", 6000),
		rr("p1", "inactive", 100),
		rr("p2", "idle", 9000),
		rr("p3", "failed", 50),
	}
	for i := range roster {
		if strings.HasPrefix(roster[i].SessionID, "p") {
			roster[i].Pinned = true
		}
	}
	opts := dashboard.DashboardViewOptions{PinnedIDs: []string{"p3", "p1", "p2"}}
	rows := dashboard.BuildDashboardRows(roster, opts, now)

	// First block: pinned in the manual PinnedIDs order, regardless of time.
	if rows[0].Kind != dashboard.RowSectionHeader || rows[0].Group != "pinned" {
		t.Fatalf("first row = %+v, want pinned header", rows[0])
	}
	var pinnedIDs []string
	for _, r := range rows[1:4] {
		if r.Kind != dashboard.RowEntry || r.Group != "pinned" {
			t.Fatalf("row 1..3 should be pinned entries: %+v", r)
		}
		pinnedIDs = append(pinnedIDs, r.SessionID)
	}
	wantPinned := []string{"p3", "p1", "p2"}
	if strings.Join(pinnedIDs, ",") != strings.Join(wantPinned, ",") {
		t.Fatalf("pinned order = %v, want %v", pinnedIDs, wantPinned)
	}

	// Then the remaining groups strictly in 6-state priority order.
	got := headerOrder(rows)
	want := []string{"pinned", "needs_input", "working", "idle", "inactive", "completed", "failed"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("group order = %v, want %v", got, want)
	}
	// Inactive is collapsed by default: header present with true count, no entries.
	for _, r := range rows {
		if r.Group == "inactive" && r.Kind == dashboard.RowSectionHeader && r.Count != 1 {
			t.Fatalf("inactive header count = %d, want 1", r.Count)
		}
		if r.Group == "inactive" && r.Kind == dashboard.RowEntry {
			t.Fatalf("inactive entry visible while collapsed: %+v", r)
		}
	}
}

func TestBuildDashboardRowsIdleFoldRule(t *testing.T) {
	now := int64(100_000_000)
	agesMin := []int{1, 2, 3, 4, 5, 6, 7, 8, 30, 45, 90, 120, 180, 240, 480}
	var roster []reducer.RosterRow
	for i, age := range agesMin {
		r := rr(fmt.Sprintf("s%02d", i), "idle", now-int64(age)*60_000)
		roster = append(roster, r)
	}
	rows := dashboard.BuildDashboardRows(roster, dashboard.DashboardViewOptions{}, now)

	// Idle header carries the true total (15).
	var idleHeader *dashboard.Row
	var more *dashboard.Row
	var idleEntries []dashboard.Row
	for i := range rows {
		r := rows[i]
		if r.Group != "idle" {
			continue
		}
		switch r.Kind {
		case dashboard.RowSectionHeader:
			idleHeader = &rows[i]
		case dashboard.RowMore:
			more = &rows[i]
		case dashboard.RowEntry:
			idleEntries = append(idleEntries, r)
		}
	}
	if idleHeader == nil || idleHeader.Count != 15 {
		t.Fatalf("idle header = %+v, want count 15", idleHeader)
	}
	// Visible = newest 8 ∪ within 1h (ages 30 and 45 minutes add two more) = 10.
	if len(idleEntries) != 10 {
		t.Fatalf("visible idle entries = %d, want 10", len(idleEntries))
	}
	visible := map[string]bool{}
	for _, e := range idleEntries {
		visible[e.SessionID] = true
	}
	for i := 0; i < 8; i++ {
		if !visible[fmt.Sprintf("s%02d", i)] {
			t.Fatalf("newest entry s%02d not visible", i)
		}
	}
	for _, i := range []int{8, 9} { // 30 and 45 minutes old
		if !visible[fmt.Sprintf("s%02d", i)] {
			t.Fatalf("recent (<1h) entry s%02d not visible", i)
		}
	}
	for _, i := range []int{10, 11, 12, 13, 14} { // 90m+ old
		if visible[fmt.Sprintf("s%02d", i)] {
			t.Fatalf("old entry s%02d should be folded", i)
		}
	}
	if more == nil || more.Count != 5 || more.Label != "5 more" {
		t.Fatalf("more row = %+v, want '5 more' (count 5)", more)
	}

	// Expanding "more" shows all 15 and drops the MoreRow.
	rows = dashboard.BuildDashboardRows(roster, dashboard.DashboardViewOptions{ExpandedMore: map[string]bool{"idle": true}}, now)
	count := 0
	for _, r := range rows {
		if r.Group == "idle" {
			if r.Kind == dashboard.RowEntry {
				count++
			}
			if r.Kind == dashboard.RowMore {
				t.Fatal("MoreRow present after expanding idle")
			}
		}
	}
	if count != 15 {
		t.Fatalf("expanded idle entries = %d, want 15", count)
	}
}

func TestBuildDashboardRowsInactiveCollapsedByDefault(t *testing.T) {
	now := int64(10_000_000)
	var roster []reducer.RosterRow
	for i := 0; i < 4; i++ {
		roster = append(roster, rr(fmt.Sprintf("in%d", i), "inactive", now-int64(i)*1000))
	}
	roster = append(roster, rr("id1", "idle", now))

	rows := dashboard.BuildDashboardRows(roster, dashboard.DashboardViewOptions{}, now)
	inactiveCount := 0
	for _, r := range rows {
		if r.Group == "inactive" && r.Kind == dashboard.RowEntry {
			inactiveCount++
		}
		if r.Group == "inactive" && r.Kind == dashboard.RowSectionHeader && r.Count != 4 {
			t.Fatalf("inactive header count = %d, want 4", r.Count)
		}
	}
	if inactiveCount != 0 {
		t.Fatalf("inactive entries visible by default: %d", inactiveCount)
	}

	rows = dashboard.BuildDashboardRows(roster, dashboard.DashboardViewOptions{
		CollapsedGroups: map[string]bool{"inactive": false},
	}, now)
	inactiveCount = 0
	for _, r := range rows {
		if r.Group == "inactive" && r.Kind == dashboard.RowEntry {
			inactiveCount++
		}
	}
	if inactiveCount != 4 {
		t.Fatalf("expanded inactive entries = %d, want 4", inactiveCount)
	}
}

func TestBuildDashboardRowsFilterSuspendsFolding(t *testing.T) {
	now := int64(100_000_000)
	var roster []reducer.RosterRow
	for i := 0; i < 40; i++ {
		r := rr(fmt.Sprintf("s%02d", i), "idle", now-int64(i)*3*60_000)
		roster = append(roster, r)
	}
	// Mark one old folded idle entry with a searchable title.
	roster[30].Title = "needle session"
	// And one inactive entry.
	in := rr("in1", "inactive", now-5000)
	in.Title = "needle inactive"
	roster = append(roster, in)

	rows := dashboard.BuildDashboardRows(roster, dashboard.DashboardViewOptions{Filter: "needle"}, now)
	ids := entryIDs(rows)
	if len(ids) != 2 {
		t.Fatalf("filter entries = %v, want exactly the 2 matching", ids)
	}
	for _, r := range rows {
		if r.Kind == dashboard.RowMore {
			t.Fatalf("MoreRow present while filtering: %+v", r)
		}
	}
	if !strings.Contains(strings.Join(ids, ","), "s30") || !strings.Contains(strings.Join(ids, ","), "in1") {
		t.Fatalf("filtered entries = %v, want s30 and in1", ids)
	}

	// Clearing the filter restores folding (MoreRow + collapsed inactive).
	rows = dashboard.BuildDashboardRows(roster, dashboard.DashboardViewOptions{}, now)
	sawMore := false
	sawInactiveEntry := false
	for _, r := range rows {
		if r.Kind == dashboard.RowMore {
			sawMore = true
		}
		if r.Group == "inactive" && r.Kind == dashboard.RowEntry {
			sawInactiveEntry = true
		}
	}
	if !sawMore {
		t.Fatal("clearing filter did not restore idle folding (no MoreRow)")
	}
	if sawInactiveEntry {
		t.Fatal("clearing filter did not restore inactive collapse")
	}
}

func dashboardFixture() dashboard.DashboardModel {
	now := int64(100_000_000)
	roster := []reducer.RosterRow{
		{SessionID: "s-need", Title: "Fix login bug", Cwd: "/ws/app", Activity: "needs_input", Resident: true, LastChangeUnixMS: now - 60_000, Pinned: true, LastTurnSummary: "waiting for approval"},
		{SessionID: "s-work", Title: "Refactor parser", Cwd: "/ws/app", Activity: "working", Resident: true, LastChangeUnixMS: now - 5_000, LastTurnSummary: "running tests"},
		{SessionID: "s-idle", Title: "Docs update", Cwd: "/ws/docs", Activity: "idle", Resident: true, LastChangeUnixMS: now - 120_000, Pinned: true},
		{SessionID: "s-idl2", Title: "Release notes", Cwd: "/ws/docs", Activity: "idle", Resident: true, LastChangeUnixMS: now - 3_600_000},
		{SessionID: "s-inact", Title: "Old session", Cwd: "/ws/old", Activity: "inactive", LastChangeUnixMS: now - 86_400_000},
	}
	opts := dashboard.DashboardViewOptions{
		PinnedIDs:      []string{"s-need", "s-idle"},
		SelectedIndex:  3,
		PreviewEnabled: true,
	}
	rows := dashboard.BuildDashboardRows(roster, opts, now)
	return dashboard.DashboardModel{
		HeaderLeft: "/ws/app · main",
		Options:    opts,
		Rows:       rows,
		Counts:     map[string]int{"needs_input": 1, "working": 1, "idle": 2},
		Dispatch:   "type a new task…",
		PeekTitle:  "Docs update",
		PeekLines:  []string{"last: updated README", "tools: read ✓"},
	}
}

func TestDashboardViewGoldenWideAndNarrow(t *testing.T) {
	now := int64(100_000_000)
	sizes := []struct{ w, h int }{{120, 30}, {60, 20}}
	dir := filepath.Join("..", "testdata", "dashboard")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range sizes {
		out := dashboard.RenderDashboard(dashboardFixture(), sz.w, sz.h, theme.Terminal(), now)
		lines := strings.Split(out, "\n")
		if len(lines) != sz.h {
			t.Fatalf("%dx%d: %d lines, want %d", sz.w, sz.h, len(lines), sz.h)
		}
		for i, l := range lines {
			if w := textutil.Width(l); w != sz.w {
				t.Fatalf("%dx%d line %d width %d != %d: %q", sz.w, sz.h, i, w, sz.w, l)
			}
		}
		if !strings.Contains(out, "awaiting") || !strings.Contains(out, "+ New Agent") || !strings.Contains(out, "Ctrl+T pin") {
			t.Fatalf("rendered dashboard lacks header chips / actions / footer:\n%s", out)
		}
		name := fmt.Sprintf("dashboard_%dx%d.golden", sz.w, sz.h)
		p := filepath.Join(dir, name)
		got := out + "\n"
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
		}
		if string(want) != got {
			t.Errorf("golden mismatch %s:\n--- want ---\n%s\n--- got ---\n%s", name, string(want), got)
		}
	}
}

func TestProptestDashboardRowsNeverOverflowWidth(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	activities := []string{"needs_input", "working", "idle", "inactive", "completed", "failed"}
	now := int64(100_000_000)
	for i := 0; i < 200; i++ {
		n := rng.Intn(25)
		roster := make([]reducer.RosterRow, 0, n)
		for j := 0; j < n; j++ {
			r := rr(fmt.Sprintf("s%02d", j), activities[rng.Intn(len(activities))], now-int64(rng.Intn(10_000_000)))
			r.Title = fmt.Sprintf("任务 title-%d 中文长标题 %s", j, strings.Repeat("x", rng.Intn(40)))
			r.LastTurnSummary = strings.Repeat("summary ", rng.Intn(12))
			r.Pinned = rng.Intn(5) == 0
			roster = append(roster, r)
		}
		opts := dashboard.DashboardViewOptions{
			Grouping:     dashboard.Grouping(rng.Intn(2)),
			Filter:       []string{"", "s0", "state:working", "中文"}[rng.Intn(4)],
			PinnedIDs:    []string{},
			ExpandedMore: map[string]bool{"idle": rng.Intn(3) == 0},
		}
		rows := dashboard.BuildDashboardRows(roster, opts, now)
		opts.SelectedIndex = rng.Intn(len(rows)+1) - 1
		m := dashboard.DashboardModel{
			HeaderLeft: "/workspace/项目 · main",
			Options:    opts,
			Rows:       rows,
			Counts:     map[string]int{"needs_input": rng.Intn(4), "working": rng.Intn(4), "idle": rng.Intn(30)},
			Dispatch:   strings.Repeat("draft ", rng.Intn(20)),
		}
		width := 30 + rng.Intn(110)
		height := 10 + rng.Intn(30)
		out := dashboard.RenderDashboard(m, width, height, theme.Terminal(), now)
		lines := strings.Split(out, "\n")
		if len(lines) != height {
			t.Fatalf("case %d: %d lines, want %d", i, len(lines), height)
		}
		for li, l := range lines {
			if w := textutil.Width(l); w > width {
				t.Fatalf("case %d line %d width %d > %d: %q", i, li, w, width, l)
			}
		}
	}
}

// ---- 0823 interaction tests ----

func findEffect[T dashboard.Effect](effs []dashboard.Effect) (T, bool) {
	var zero T
	for _, e := range effs {
		if v, ok := e.(T); ok {
			return v, true
		}
	}
	return zero, false
}

func stateWithRoster(rows ...reducer.RosterRow) dashboard.UXState {
	st := dashboard.NewUXState()
	for _, r := range rows {
		st.UiState.Roster[r.SessionID] = r
	}
	return st
}

func key(k dashboard.KeyKind) dashboard.KeyEvent { return dashboard.KeyEvent{Kind: k} }

func TestEscLadderSixStepsAndNeverClearsDraft(t *testing.T) {
	now := int64(100_000_000)
	st := stateWithRoster(
		rr("abc-one", "idle", now-1000),
		rr("abc-two", "idle", now-2000),
	)
	st.Draft = "重要草稿"
	st.FocusZone = dashboard.ZoneDispatch
	st.SearchActive = true
	st.Filter = "abc"
	st.PeekOpen = true

	// Select the first visible entry row via keyboard navigation.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyDown), now)
	if st.SelectedIndex < 0 {
		t.Fatal("KeyDown did not select a row")
	}

	// Esc 1: closes search.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if st.SearchActive {
		t.Fatal("Esc 1 did not close search mode")
	}
	if st.Draft != "重要草稿" {
		t.Fatalf("Esc 1 changed Draft to %q", st.Draft)
	}
	// Esc 2: closes peek.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if st.PeekOpen {
		t.Fatal("Esc 2 did not close peek")
	}
	if st.Draft != "重要草稿" {
		t.Fatalf("Esc 2 changed Draft to %q", st.Draft)
	}
	// Esc 3: clears filter.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if st.Filter != "" {
		t.Fatalf("Esc 3 did not clear filter: %q", st.Filter)
	}
	if st.Draft != "重要草稿" {
		t.Fatalf("Esc 3 changed Draft to %q", st.Draft)
	}
	// Esc 4: leaves the dispatch input focus (keeps draft).
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if st.FocusZone != dashboard.ZoneActions {
		t.Fatalf("Esc 4 FocusZone = %v, want ZoneActions", st.FocusZone)
	}
	if st.Draft != "重要草稿" {
		t.Fatalf("Esc 4 changed Draft to %q", st.Draft)
	}
	// Esc 5: clears row selection.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if st.SelectedIndex != -1 {
		t.Fatalf("Esc 5 SelectedIndex = %d, want -1", st.SelectedIndex)
	}
	if st.Draft != "重要草稿" {
		t.Fatalf("Esc 5 changed Draft to %q", st.Draft)
	}
	// Esc 6: quits (recommends disconnect, server keeps running).
	st, effs := dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if _, ok := findEffect[dashboard.QuitUI](effs); !ok {
		t.Fatalf("Esc 6 effects = %#v, want QuitUI", effs)
	}
	if st.Draft != "重要草稿" {
		t.Fatalf("Esc 6 changed Draft to %q", st.Draft)
	}
}

func TestDeleteArmedWindowAndOtherKeyCancel(t *testing.T) {
	now := int64(100_000_000)
	mk := func() dashboard.UXState {
		st := stateWithRoster(rr("s1", "idle", now))
		st, _ = dashboard.HandleKey(st, key(dashboard.KeyDown), now-10)
		return st
	}

	// First Ctrl+X arms only.
	st := mk()
	st, effs := dashboard.HandleKey(st, key(dashboard.KeyCtrlX), now)
	if _, ok := findEffect[dashboard.SendSessionDelete](effs); ok {
		t.Fatal("first Ctrl+X already produced a delete effect")
	}
	if st.DeleteArmedID != "s1" || st.DeleteArmedUntilMS != now+2000 {
		t.Fatalf("armed state = (%q,%d), want (s1,%d)", st.DeleteArmedID, st.DeleteArmedUntilMS, now+2000)
	}
	// Second Ctrl+X within 2s deletes.
	st, effs = dashboard.HandleKey(st, key(dashboard.KeyCtrlX), now+1000)
	del, ok := findEffect[dashboard.SendSessionDelete](effs)
	if !ok || del.SessionID != "s1" {
		t.Fatalf("second Ctrl+X effects = %#v, want SendSessionDelete s1", effs)
	}
	if st.DeleteArmedID != "" {
		t.Fatalf("armed state not cleared after delete: %q", st.DeleteArmedID)
	}

	// Second Ctrl+X after the 2s window only re-arms.
	st = mk()
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyCtrlX), now)
	st, effs = dashboard.HandleKey(st, key(dashboard.KeyCtrlX), now+2100)
	if _, ok := findEffect[dashboard.SendSessionDelete](effs); ok {
		t.Fatal("expired window still deleted the session")
	}
	if st.DeleteArmedID != "s1" || st.DeleteArmedUntilMS != now+2100+2000 {
		t.Fatalf("re-arm state = (%q,%d), want (s1,%d)", st.DeleteArmedID, st.DeleteArmedUntilMS, now+4100)
	}

	// Any other key cancels the armed window.
	st = mk()
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyCtrlX), now)
	if st.DeleteArmedID != "s1" {
		t.Fatal("not armed")
	}
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyDown), now+100)
	if st.DeleteArmedID != "" || st.DeleteArmedUntilMS != 0 {
		t.Fatalf("other key did not cancel armed state: (%q,%d)", st.DeleteArmedID, st.DeleteArmedUntilMS)
	}
	st, effs = dashboard.HandleKey(st, key(dashboard.KeyCtrlX), now+500)
	if _, ok := findEffect[dashboard.SendSessionDelete](effs); ok {
		t.Fatal("Ctrl+X after cancellation deleted instead of re-arming")
	}
}

func TestWorkingRowCtrlXOnlyCancelsTurn(t *testing.T) {
	now := int64(100_000_000)
	st := stateWithRoster(rr("w1", "working", now))
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyDown), now)
	for i, at := range []int64{now, now + 500} {
		_, effs := dashboard.HandleKey(st, key(dashboard.KeyCtrlX), at)
		if _, ok := findEffect[dashboard.SendSessionDelete](effs); ok {
			t.Fatalf("Ctrl+X #%d on a working row produced SendSessionDelete", i+1)
		}
		c, ok := findEffect[dashboard.SendSessionCancel](effs)
		if !ok || c.SessionID != "w1" {
			t.Fatalf("Ctrl+X #%d effects = %#v, want SendSessionCancel w1", i+1, effs)
		}
	}
}

func TestDetailCycleFollowsVisibleOrder(t *testing.T) {
	now := int64(100_000_000)
	st := stateWithRoster(
		rr("a", "idle", now-1000), // newest -> first
		rr("c", "idle", now-3000),
		rr("b", "idle", now-2000),
	)
	// Navigate to the first visible entry and open it.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyDown), now)
	if st.SelectedIndex < 0 || st.Rows[st.SelectedIndex].SessionID != "a" {
		t.Fatalf("first visible entry = %+v", st.Rows[st.SelectedIndex])
	}
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEnter), now)
	if st.View != reducer.ViewSession || st.ActiveSessionID != "a" || st.DetailIndex != 0 {
		t.Fatalf("after Enter: view=%v active=%q idx=%d", st.View, st.ActiveSessionID, st.DetailIndex)
	}
	// Next cycles a -> b -> c -> a.
	for _, want := range []string{"b", "c", "a"} {
		st, _ = dashboard.HandleKey(st, key(dashboard.KeyNextSession), now)
		if st.ActiveSessionID != want {
			t.Fatalf("next session = %q, want %q", st.ActiveSessionID, want)
		}
	}
	// Prev wraps a -> c.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyPrevSession), now)
	if st.ActiveSessionID != "c" {
		t.Fatalf("prev session = %q, want c", st.ActiveSessionID)
	}
	// Ctrl+\ returns to dashboard with the same session still selected.
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyCtrlBackslash), now)
	if st.View != reducer.ViewDashboard {
		t.Fatalf("after Ctrl+\\ view = %v, want dashboard", st.View)
	}
	if st.SelectedIndex < 0 || st.Rows[st.SelectedIndex].SessionID != "c" {
		t.Fatalf("selection after returning = %+v, want session c", st.Rows[st.SelectedIndex])
	}

	// Detail-view Esc also returns to the dashboard (does not quit).
	st, _ = dashboard.HandleKey(st, key(dashboard.KeyEnter), now)
	st, effs := dashboard.HandleKey(st, key(dashboard.KeyEsc), now)
	if st.View != reducer.ViewDashboard {
		t.Fatalf("Esc in detail view: view = %v, want dashboard", st.View)
	}
	if _, ok := findEffect[dashboard.QuitUI](effs); ok {
		t.Fatal("Esc in detail view quit the UI instead of returning to dashboard")
	}
}
