package wfcontinue

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// ViewFromSession extracts the resolver view from a durable session. Missing
// layers stay empty; only an unreadable document is an error.
func ViewFromSession(sess *wfdurable.Session, conv wfdurable.ConversationID, sessionID string) (View, error) {
	v := View{
		SessionID: sessionID,
		UpdatedAt: sess.LastUsed(),
	}
	v.Cwd = sess.Agent(conv).Cwd
	v.GitRoot = findGitRoot(v.Cwd)

	entries := sess.Entries(conv)
	for _, e := range entries {
		switch e.Kind {
		case wfdurable.KindCompaction:
			var data struct {
				Summary string `json:"summary"`
			}
			if json.Unmarshal(e.Data, &data) == nil && data.Summary != "" {
				v.Handoff = &Handoff{Summary: data.Summary}
			}
		case wfdurable.KindRewind:
			v.Rewind = &RewindInfo{To: fmt.Sprintf("seq:%d", e.Seq)}
		}
		for _, m := range e.Model {
			switch it := m.(type) {
			case message.ItemUser:
				text := itemText(it.Content)
				// Harness-injected context is not the user's request.
				if message.IsSyntheticUser(it) || strings.HasPrefix(text, "<runtime-context>") {
					continue
				}
				if text != "" {
					v.LastUser = text
				}
			case message.ItemAssistant:
				if text := assistantText(it.Content); text != "" {
					v.LastAssistant = text
				}
			case message.ItemToolResult:
				if it.IsError {
					v.LastFailure = &Failure{
						Signature: "tool_result:" + string(it.ID),
						Message:   itemText(it.Content),
						Retryable: true,
					}
				}
			}
		}
	}

	if d, ok := sess.Document(conv, "wf.plan"); ok {
		var doc struct {
			State    string `json:"state"`
			Goal     string `json:"goal"`
			PlanFile string `json:"plan_file"`
		}
		if err := json.Unmarshal(d.Value, &doc); err != nil {
			return v, &wfcore.WFError{Code: wfcore.WF5405, Op: "state_corrupt", Msg: "wf.plan is unreadable"}
		}
		v.Plan = &PlanState{Approved: doc.State == "approved", Steps: parsePlanFile(doc.PlanFile)}
		if doc.Goal != "" && v.Goal == nil {
			v.Goal = &GoalRef{Objective: doc.Goal, Phase: "active"}
		}
	}
	if d, ok := sess.Document(conv, "wf.todo"); ok {
		var doc struct {
			Items []struct {
				ID      string `json:"id"`
				Content string `json:"content"`
				Status  string `json:"status"`
			} `json:"items"`
		}
		if err := json.Unmarshal(d.Value, &doc); err != nil {
			return v, &wfcore.WFError{Code: wfcore.WF5405, Op: "state_corrupt", Msg: "wf.todo is unreadable"}
		}
		for _, it := range doc.Items {
			v.Todos = append(v.Todos, TodoItem{ID: it.ID, Text: it.Content, Done: it.Status == "done"})
		}
	}
	return v, nil
}

// Inject appends one user message at the leaf. It is the only write continue
// performs on the session.
func Inject(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID, text string) error {
	_, err := sess.AppendUser(ctx, conv, text)
	return err
}

func itemText(content []message.Content) string {
	var b strings.Builder
	for _, c := range content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

func assistantText(content []message.AssistantBlock) string {
	var b strings.Builder
	for _, c := range content {
		if c.Text != "" {
			b.WriteString(c.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// parsePlanFile reads `- [ ]` / `- [x]` checklist lines from the plan artifact.
func parsePlanFile(path string) []TodoItem {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []TodoItem
	for _, line := range strings.Split(string(b), "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "- [ ]"):
			out = append(out, TodoItem{Text: strings.TrimSpace(trim[len("- [ ]"):])})
		case strings.HasPrefix(trim, "- [x]"), strings.HasPrefix(trim, "- [X]"):
			out = append(out, TodoItem{Text: strings.TrimSpace(trim[len("- [x]"):]), Done: true})
		}
	}
	return out
}

func findGitRoot(dir string) string {
	if dir == "" {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
