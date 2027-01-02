package app_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func promptText(call rpcCall) string {
	list, _ := call.Params["prompt"].([]any)
	if len(list) == 0 {
		return ""
	}
	part, _ := list[0].(map[string]any)["text"].(string)
	return part
}

func TestAppDashboardCtrlNCreatesSession(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return map[string]any{"sessionId": "s-new"}
		})
	})
	h.ready()
	if !strings.Contains(h.screen(), "No active sessions") {
		t.Fatalf("expected empty dashboard:\n%s", h.screen())
	}

	h.m.RunCmd(h.m.ApplyKey(ctrlRune('n'))) // single Ctrl+N on empty Dashboard
	if calls := h.rpc.callsOf("session/new"); len(calls) != 1 {
		t.Fatalf("Ctrl+N twice on dashboard did not call session/new: %+v", calls)
	}
	st := h.m.State()
	if st.View != reducer.ViewSession || st.ActiveSessionID != "s-new" {
		t.Fatalf("Ctrl+N did not open new session: view=%v active=%q", st.View, st.ActiveSessionID)
	}

	// Non-empty dashboard: n still creates a new session, never inserts into a draft.
	h.key("esc")
	h.key("esc")
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Esc ladder did not return to dashboard: %v", h.m.State().View)
	}
	seedSession(h, "s1", "existing", "/tmp", "idle")
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('n')))
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('n')))
	if calls := h.rpc.callsOf("session/new"); len(calls) != 2 {
		t.Fatalf("Ctrl+N twice on populated dashboard did not call session/new: %+v", calls)
	}
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("n on populated dashboard did not open session: %v", h.m.State().View)
	}
}

func TestAppEmptyDashboardTypingAutoCreatesAndPrompts(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return map[string]any{"sessionId": "s-typed"}
		})
		r.setHandler("session/prompt", func(map[string]any) any { return map[string]any{} })
	})
	h.ready()

	h.runes("fix the tests")
	if !strings.Contains(h.screen(), "› fix the tests▏") {
		t.Fatalf("draft not rendered live in dispatch bar:\n%s", h.screen())
	}
	h.key("backspace")
	if !strings.Contains(h.screen(), "› fix the test▏") {
		t.Fatalf("Backspace did not edit draft:\n%s", h.screen())
	}
	h.runes("s")
	// Grok: Esc unfocuses composer without clearing draft; Ctrl+U clears it.
	h.key("esc")
	if !strings.Contains(h.screen(), "fix the tests") {
		t.Fatalf("Grok Esc cleared dashboard draft unexpectedly:\n%s", h.screen())
	}
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('u')))
	if strings.Contains(h.screen(), "fix the tests") {
		t.Fatalf("Ctrl+U did not clear dashboard draft:\n%s", h.screen())
	}
	h.runes("fix the tests")
	h.key("enter")

	creates := h.rpc.callsOf("session/new")
	if len(creates) != 1 {
		t.Fatalf("expected 1 session/new, got %d", len(creates))
	}
	prompts := h.rpc.callsOf("session/prompt")
	if len(prompts) != 1 || promptText(prompts[0]) != "fix the tests" {
		t.Fatalf("expected auto-submitted prompt %q, got %+v", "fix the tests", prompts)
	}
	if h.m.State().ActiveSessionID != "s-typed" || h.m.State().View != reducer.ViewSession {
		t.Fatalf("new session not selected: view=%v active=%q", h.m.State().View, h.m.State().ActiveSessionID)
	}
}

func TestAppLaunchFlagsInitialPromptAndResume(t *testing.T) {
	t.Run("initial prompt and cwd", func(t *testing.T) {
		h := newHarnessWithConfig(t, func(r *fakeRPC) {
			r.setHandler("session/new", func(map[string]any) any {
				return map[string]any{"sessionId": "s-cli"}
			})
			r.setHandler("session/prompt", func(map[string]any) any { return map[string]any{} })
		}, func(cfg *app.Config) {
			cfg.Cwd = "/tmp/custom-cwd"
			cfg.InitialPrompt = "hello from cli"
		})
		h.ready()
		creates := h.rpc.callsOf("session/new")
		if len(creates) != 1 || creates[0].Params["cwd"] != "/tmp/custom-cwd" {
			t.Fatalf("session/new did not use configured cwd: %+v", creates)
		}
		prompts := h.rpc.callsOf("session/prompt")
		if len(prompts) != 1 || promptText(prompts[0]) != "hello from cli" {
			t.Fatalf("initial prompt not submitted: %+v", prompts)
		}
		if h.m.State().View != reducer.ViewSession || h.m.State().ActiveSessionID != "s-cli" {
			t.Fatalf("launch flag did not select new session: %v %q", h.m.State().View, h.m.State().ActiveSessionID)
		}
	})

	t.Run("start new only", func(t *testing.T) {
		h := newHarnessWithConfig(t, func(r *fakeRPC) {
			r.setHandler("session/new", func(map[string]any) any {
				return map[string]any{"sessionId": "s-flag"}
			})
		}, func(cfg *app.Config) { cfg.StartNew = true })
		h.ready()
		if len(h.rpc.callsOf("session/new")) != 1 || len(h.rpc.callsOf("session/prompt")) != 0 {
			t.Fatalf("--new did not start exactly one empty session: %+v", h.rpc.callsOf("session/new"))
		}
	})

	t.Run("resume session", func(t *testing.T) {
		h := newHarnessWithConfig(t, func(r *fakeRPC) {
			r.sessions = []map[string]any{{"sessionId": "resume-1"}}
			r.roster = []map[string]any{{"sessionId": "resume-1", "title": "resumed-session", "activity": "idle"}}
		}, func(cfg *app.Config) { cfg.ResumeSession = "resume-1" })
		h.ready()
		st := h.m.State()
		if st.View != reducer.ViewSession || st.ActiveSessionID != "resume-1" {
			t.Fatalf("--resume did not select session: view=%v active=%q", st.View, st.ActiveSessionID)
		}
		loads := h.rpc.callsOf("session/load")
		if len(loads) == 0 || loads[len(loads)-1].Params["sessionId"] != "resume-1" {
			t.Fatalf("--resume did not call session/load: %+v", loads)
		}
		if len(h.rpc.callsOf("session/new")) != 0 {
			t.Fatalf("--resume must not create a session")
		}
	})
}

func TestAppMissingModelShowsActionableSetupHint(t *testing.T) {
	want := "No model configured — export OPENAI_API_KEY / ANTHROPIC_API_KEY or run: wf init"
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return rpcFailure{
				Code: -32000, Message: "no model selected",
				Data: client.ErrorData{Code: "WF2001"},
			}
		})
	})
	h.ready()
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('n'))) // single Ctrl+N on empty Dashboard
	if strings.Count(h.screen(), want) != 1 {
		t.Fatalf("session/new WF2001 should show exactly one hint %q:\n%s", want, h.screen())
	}

	// session/prompt WF2001 must show the same hint.
	h2 := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/prompt", func(map[string]any) any {
			return rpcFailure{
				Code: -32000, Message: "no model selected",
				Data: client.ErrorData{Code: "WF2001"},
			}
		})
	})
	h2.ready()
	seedSession(h2, "s1", "hint-session", "/tmp", "idle")
	h2.m.SelectSession("s1")
	h2.runes("hello")
	h2.key("enter")
	if strings.Count(h2.screen(), want) != 1 {
		t.Fatalf("session/prompt WF2001 should show exactly one hint %q:\n%s", want, h2.screen())
	}
}
