package wfengine

import (
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

const (
	// maxEmptyRecoveries caps how many times an empty / reasoning-only
	// assistant message is nudged back into the loop before the turn errors.
	maxEmptyRecoveries = 2
	// maxTruncRecoveries matches Claude Code's max-output recovery budget:
	// a length-stopped text answer is continued instead of reported complete.
	maxTruncRecoveries = 3

	emptyRecoveryText      = "Your last response was empty. Continue the task: call a tool if work remains, or give the user a complete answer."
	truncRecoveryText      = "Output token limit hit. Resume directly from where you stopped — do not repeat text you already wrote, no apology, no recap. Break remaining work into smaller pieces."
	truncBlankRecoveryText = "Output token limit hit before any visible response or tool call was produced. Keep reasoning brief and respond directly with a tool call or a concise answer."
	toolUseNoCallText      = "The last response ended as a tool call, but no complete tool call arrived. Re-issue the tool call with a name and complete JSON arguments."
)

// assistantVisibleText is the user-facing assistant text, ignoring reasoning.
func assistantVisibleText(a message.ItemAssistant) string {
	var b strings.Builder
	for _, blk := range a.Content {
		if blk.Type == "" || blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

func isBlankAssistant(a message.ItemAssistant) bool {
	return strings.TrimSpace(assistantVisibleText(a)) == ""
}

// fillEmptyToolResults replaces blank tool output with a short marker. Some
// models treat an empty tool_result at the prompt tail as a turn boundary and
// stall with zero output (Claude Code inc-4586). Silent-success commands such
// as `mkdir` legitimately produce no stdout.
func fillEmptyToolResults(calls []message.ItemToolCall, results []message.Message) {
	for i, m := range results {
		tr, ok := m.(message.ItemToolResult)
		if !ok || !toolResultBlank(tr) {
			continue
		}
		name := "tool"
		if i < len(calls) && calls[i].Name != "" {
			name = calls[i].Name
		}
		marker := "(" + name + " completed with no output)"
		if tr.IsError {
			marker = "(" + name + " failed with no error text)"
		}
		tr.Content = []message.Content{{Type: "text", Text: marker}}
		results[i] = tr
	}
}

func toolResultBlank(tr message.ItemToolResult) bool {
	if len(tr.Content) == 0 {
		return true
	}
	for _, c := range tr.Content {
		if strings.TrimSpace(c.Text) != "" {
			return false
		}
	}
	return true
}

func registryFailureText(err error) string {
	if err == nil {
		return "tool registry failure: the registry returned fewer results than calls"
	}
	return "tool registry failure: " + err.Error()
}

func guardReminderText(call message.ItemToolCall, res message.ItemToolResult, n int) string {
	errText := ""
	for _, c := range res.Content {
		errText += c.Text
	}
	errText = strings.TrimSpace(errText)
	if errText == "" {
		errText = "(no error text)"
	}
	if len(errText) > 400 {
		errText = errText[:400] + "…"
	}
	return fmt.Sprintf("WF9001: tool %q failed %d times with the same error:\n%s\nDo not retry the same call. Change the arguments or use a different tool.", call.Name, n, errText)
}

// injectReminder appends a harness user message and, when a log is present,
// persists it so a later compaction or resume sends the same request.
func injectReminder(cx *wfcore.TurnCtx, gen message.Generation, id, text string) (message.ItemUser, error) {
	u := message.ItemUser{
		ID: message.MessageID(id), Gen: gen,
		SyntheticReason: message.SyntheticSystemReminder,
		Content:         []message.Content{{Type: "text", Text: text}},
	}
	if cx == nil || cx.Log == nil {
		return u, nil
	}
	ul, ok := cx.Log.(wfcore.UserLogger)
	if !ok {
		return u, &wfcore.WFError{Code: wfcore.WF7003, Op: "user_log_unsupported",
			Msg: "the turn log cannot persist harness reminders"}
	}
	if err := ul.RecordUser(u); err != nil {
		return u, err
	}
	return u, nil
}

func isRecoveryReminderID(id message.MessageID) bool {
	return id == "trunc-continue" || id == "empty-continue" || id == "tooluse-continue"
}

// hasTailRecoveryReminder reports whether the last wire-visible item in msgs
// is already a turn-recovery reminder. Skipping duplicate injections prevents
// back-to-back recovery instructions when blank or reasoning-only retries stack.
func hasTailRecoveryReminder(msgs []message.Message) bool {
	for i := len(msgs) - 1; i >= 0; i-- {
		if a, ok := msgs[i].(message.ItemAssistant); ok && isBlankAssistant(a) {
			continue
		}
		u, ok := msgs[i].(message.ItemUser)
		return ok && u.SyntheticReason == message.SyntheticSystemReminder && isRecoveryReminderID(u.ID)
	}
	return false
}
