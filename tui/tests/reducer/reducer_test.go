package reducer_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
)

func upd(sid string, seq, gen uint64, body string) reducer.ServerUpdateMsg {
	return reducer.ServerUpdateMsg{SessionID: sid, Update: json.RawMessage(body), Seq: seq, Generation: gen}
}

func chunk(text string) string {
	return fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%q}}`, text)
}

func mustReduce(t *testing.T, st *reducer.UiState, msgs ...reducer.Msg) *reducer.UiState {
	t.Helper()
	for _, m := range msgs {
		st, _ = reducer.Reduce(st, m)
	}
	return st
}

func sessionOf(t *testing.T, st *reducer.UiState, sid string) *reducer.SessionModel {
	t.Helper()
	sm := st.Sessions[sid]
	if sm == nil {
		t.Fatalf("session %s missing from state", sid)
	}
	return sm
}

func findToolEntry(t *testing.T, sm *reducer.SessionModel, id string) reducer.Entry {
	t.Helper()
	for _, e := range sm.Entries {
		if e.ToolCallID == id {
			return e
		}
	}
	t.Fatalf("tool entry %s missing", id)
	return reducer.Entry{}
}

func TestReducerToolUpdateMergesPartialFields(t *testing.T) {
	st := reducer.NewState()
	st = mustReduce(t, st,
		upd("s1", 1, 1, `{"sessionUpdate":"tool_call","toolCallId":"tc1","title":"写文件","kind":"edit","rawInput":{"path":"a.txt"},"status":"pending"}`),
	)
	st = mustReduce(t, st, upd("s1", 2, 1, `{"sessionUpdate":"tool_call_update","toolCallId":"tc1","status":"in_progress"}`))
	e := findToolEntry(t, sessionOf(t, st, "s1"), "tc1")
	if e.Title != "写文件" {
		t.Fatalf("title lost after partial update: %q", e.Title)
	}
	if e.ToolKind != "edit" {
		t.Fatalf("kind lost: %q", e.ToolKind)
	}
	if e.ToolStatus != "in_progress" {
		t.Fatalf("status = %q, want in_progress", e.ToolStatus)
	}
	if !strings.Contains(e.RawInput, "a.txt") {
		t.Fatalf("rawInput lost: %q", e.RawInput)
	}

	// A content-only update replaces the content array but keeps title/kind/
	// status and rawInput.
	st = mustReduce(t, st, upd("s1", 3, 1,
		`{"sessionUpdate":"tool_call_update","toolCallId":"tc1","content":[{"type":"content","content":{"type":"text","text":"done ok"}},{"type":"diff","path":"a.txt","oldText":"x","newText":"y"}]}`))
	e = findToolEntry(t, sessionOf(t, st, "s1"), "tc1")
	if e.Title != "写文件" || e.ToolKind != "edit" {
		t.Fatalf("title/kind lost after content update: %+v", e)
	}
	if e.ToolStatus != "in_progress" {
		t.Fatalf("status changed by content-only update: %q", e.ToolStatus)
	}
	if !strings.Contains(e.RawInput, "a.txt") {
		t.Fatalf("rawInput lost after content update: %q", e.RawInput)
	}
	if e.RawOutput != "done ok" {
		t.Fatalf("rawOutput = %q, want %q", e.RawOutput, "done ok")
	}
	if len(e.Diffs) != 1 || e.Diffs[0].Path != "a.txt" || e.Diffs[0].NewText != "y" {
		t.Fatalf("diffs = %+v", e.Diffs)
	}

	// A repeated tool_call for the same id must merge, never duplicate.
	st = mustReduce(t, st, upd("s1", 4, 1, `{"sessionUpdate":"tool_call","toolCallId":"tc1","title":"写文件 v2"}`))
	sm := sessionOf(t, st, "s1")
	count := 0
	for _, en := range sm.Entries {
		if en.ToolCallID == "tc1" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("toolCallId tc1 has %d entries, want exactly 1", count)
	}
	if got := findToolEntry(t, sm, "tc1").Title; got != "写文件 v2" {
		t.Fatalf("merged title = %q, want 写文件 v2", got)
	}
}

func TestReducerIgnoresDuplicateAndStaleSeq(t *testing.T) {
	st := reducer.NewState()
	st = mustReduce(t, st, upd("s1", 5, 2, chunk("hello ")))
	st = mustReduce(t, st, upd("s1", 5, 2, chunk("DUPLICATE")))
	st = mustReduce(t, st, upd("s1", 4, 2, chunk("OLDER")))
	st = mustReduce(t, st, upd("s1", 99, 1, chunk("STALE-GENERATION")))
	sm := sessionOf(t, st, "s1")
	if len(sm.Entries) != 1 || sm.Entries[0].Text != "hello " {
		t.Fatalf("stale events were applied: %+v", sm.Entries)
	}
	st = mustReduce(t, st, upd("s1", 6, 2, chunk("world")))
	sm = sessionOf(t, st, "s1")
	if sm.Entries[0].Text != "hello world" {
		t.Fatalf("text = %q, want %q", sm.Entries[0].Text, "hello world")
	}
}

func TestReducerInteractionResolvedDismissesModal(t *testing.T) {
	st := reducer.NewState()
	st = mustReduce(t, st, reducer.InteractionRequestedMsg{Interaction: reducer.Interaction{
		ID: "i1", SessionID: "s1", Kind: "permission",
	}})
	if len(st.Interactions) != 1 {
		t.Fatalf("open interactions = %d, want 1", len(st.Interactions))
	}
	// Unknown ids are a no-op and keep the real modal open.
	st = mustReduce(t, st, reducer.InteractionResolvedMsg{InteractionID: "does-not-exist"})
	if len(st.Interactions) != 1 {
		t.Fatalf("unknown resolve changed state: %+v", st.Interactions)
	}
	st = mustReduce(t, st, reducer.InteractionResolvedMsg{InteractionID: "i1"})
	if len(st.Interactions) != 0 {
		t.Fatalf("resolved modal still open: %+v", st.Interactions)
	}
	// Resolving twice is harmless.
	st = mustReduce(t, st, reducer.InteractionResolvedMsg{InteractionID: "i1"})
}

func genUpdates(rng *rand.Rand, n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		switch rng.Intn(6) {
		case 0:
			out = append(out, fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"t%d "}}`, i))
		case 1:
			out = append(out, fmt.Sprintf(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"think%d"}}`, i))
		case 2:
			tc := fmt.Sprintf("tc%d", rng.Intn(4))
			out = append(out, fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":%q,"title":"tool %d","kind":"edit","rawInput":{"n":%d},"status":"pending"}`, tc, i, i))
		case 3:
			tc := fmt.Sprintf("tc%d", rng.Intn(4))
			status := []string{"in_progress", "completed", "failed"}[rng.Intn(3)]
			out = append(out, fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":%q,"status":%q}`, tc, status))
		case 4:
			tc := fmt.Sprintf("tc%d", rng.Intn(4))
			out = append(out, fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":%q,"content":[{"type":"content","content":{"type":"text","text":"out%d"}},{"type":"diff","path":"f%d.go","oldText":"a","newText":"b%d"}]}`, tc, i, i%3, i))
		default:
			out = append(out, fmt.Sprintf(`{"sessionUpdate":"plan","entries":[{"content":"step %d","status":"in_progress","priority":"high"}]}`, i))
		}
	}
	return out
}

func normalizeState(st *reducer.UiState) *reducer.SessionModel {
	sm := st.Sessions["s1"]
	if sm == nil {
		return nil
	}
	cp := *sm
	cp.Entries = append([]reducer.Entry(nil), sm.Entries...)
	for i := range cp.Entries {
		cp.Entries[i].UpdatedSeq = 0
	}
	cp.LastSeq = 0
	cp.LastGeneration = 0
	return &cp
}

func TestProptestReplayEqualsLiveAndIdempotent(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	updates := genUpdates(rng, 200)

	live := reducer.NewState()
	for i, u := range updates {
		live, _ = reducer.Reduce(live, reducer.ServerUpdateMsg{
			SessionID: "s1", Update: json.RawMessage(u), Seq: uint64(i + 1), Generation: 1,
		})
	}
	// Replay (session/load) carries no seq: applied to a fresh state it must
	// produce the same model as the live stream.
	replay := reducer.NewState()
	for _, u := range updates {
		replay, _ = reducer.Reduce(replay, reducer.ServerUpdateMsg{
			SessionID: "s1", Update: json.RawMessage(u), IsReplay: true,
		})
	}
	if !reflect.DeepEqual(normalizeState(live), normalizeState(replay)) {
		t.Fatalf("replay state differs from live state\nlive=%+v\nreplay=%+v",
			normalizeState(live), normalizeState(replay))
	}

	// Delivering the same seq-bearing events again is a no-op.
	dup := live
	for i, u := range updates {
		dup, _ = reducer.Reduce(dup, reducer.ServerUpdateMsg{
			SessionID: "s1", Update: json.RawMessage(u), Seq: uint64(i + 1), Generation: 1,
		})
	}
	if !reflect.DeepEqual(normalizeState(dup), normalizeState(live)) {
		t.Fatal("duplicate delivery changed the state")
	}
}

func TestProptestReducePureDoesNotMutateInput(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	updates := genUpdates(rng, 60)
	st := reducer.NewState()
	for i, u := range updates {
		st, _ = reducer.Reduce(st, reducer.ServerUpdateMsg{
			SessionID: "s1", Update: json.RawMessage(u), Seq: uint64(i + 1), Generation: 1,
		})
	}
	st = mustReduce(t, st,
		reducer.InteractionRequestedMsg{Interaction: reducer.Interaction{ID: "i1", SessionID: "s1", Kind: "permission"}},
		reducer.DraftMsg{SessionID: "s1", Text: "draft"},
	)
	snapshot, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []reducer.Msg{
		reducer.ServerUpdateMsg{SessionID: "s1", Update: json.RawMessage(chunk("more")), Seq: 1000, Generation: 1},
		reducer.ServerUpdateMsg{SessionID: "s1", Update: json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"tc-new","title":"x"}`), Seq: 1001, Generation: 1},
		reducer.DraftMsg{SessionID: "s1", Text: "changed"},
		reducer.InteractionResolvedMsg{InteractionID: "i1"},
		reducer.SelectSessionMsg{SessionID: "s2"},
		reducer.RosterChangedMsg{Upserts: []reducer.RosterRow{{SessionID: "s1", Activity: "working"}}},
	}
	for _, m := range msgs {
		next, _ := reducer.Reduce(st, m)
		if next == st {
			t.Fatalf("Reduce(%T) returned the same state pointer", m)
		}
		after, _ := json.Marshal(st)
		if string(after) != string(snapshot) {
			t.Fatalf("Reduce(%T) mutated its input state", m)
		}
	}
}

func TestConcurrentSessionsDoNotCrossText(t *testing.T) {
	st := reducer.NewState()
	st = mustReduce(t, st,
		upd("A", 1, 1, chunk("alpha-")),
		upd("B", 1, 1, chunk("beta-")),
		upd("A", 2, 1, chunk("one")),
		upd("B", 2, 1, chunk("two")),
	)
	st = mustReduce(t, st, reducer.SelectSessionMsg{SessionID: "B"}, reducer.DraftMsg{SessionID: "B", Text: "draft-b"})
	st = mustReduce(t, st, reducer.SelectSessionMsg{SessionID: "A"}, reducer.DraftMsg{SessionID: "A", Text: "draft-a"})
	st = mustReduce(t, st, reducer.SelectSessionMsg{SessionID: "B"})

	if got := sessionOf(t, st, "A").Entries[0].Text; got != "alpha-one" {
		t.Fatalf("session A text = %q, want alpha-one", got)
	}
	if got := sessionOf(t, st, "B").Entries[0].Text; got != "beta-two" {
		t.Fatalf("session B text = %q, want beta-two", got)
	}
	if sessionOf(t, st, "A").Draft != "draft-a" || sessionOf(t, st, "B").Draft != "draft-b" {
		t.Fatalf("drafts lost on session switch: A=%q B=%q", sessionOf(t, st, "A").Draft, sessionOf(t, st, "B").Draft)
	}
	if st.ActiveSessionID != "B" {
		t.Fatalf("active session = %q, want B", st.ActiveSessionID)
	}

	// Parallel reducers over the same base state stay isolated per session.
	base := reducer.NewState()
	outA := make(chan *reducer.UiState, 1)
	outB := make(chan *reducer.UiState, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s := base
		for i := 1; i <= 50; i++ {
			s, _ = reducer.Reduce(s, upd("A", uint64(i), 1, chunk(fmt.Sprintf("a%d", i))))
		}
		outA <- s
	}()
	go func() {
		defer wg.Done()
		s := base
		for i := 1; i <= 50; i++ {
			s, _ = reducer.Reduce(s, upd("B", uint64(i), 1, chunk(fmt.Sprintf("b%d", i))))
		}
		outB <- s
	}()
	wg.Wait()
	sa, sb := <-outA, <-outB
	if _, leaked := sa.Sessions["B"]; leaked {
		t.Fatal("session B leaked into the A reducer result")
	}
	if _, leaked := sb.Sessions["A"]; leaked {
		t.Fatal("session A leaked into the B reducer result")
	}
	if len(base.Sessions) != 0 {
		t.Fatalf("base state was mutated by parallel reducers: %d sessions", len(base.Sessions))
	}
	if strings.Contains(sa.Sessions["A"].Entries[0].Text, "b") {
		t.Fatalf("A text contaminated: %q", sa.Sessions["A"].Entries[0].Text)
	}
}
