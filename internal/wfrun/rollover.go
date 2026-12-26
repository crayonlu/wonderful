package wfrun

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

var runtimeDateRE = regexp.MustCompile(`(?m)^date:\s*([0-9]{4}-[0-9]{2}-[0-9]{2})`)

// ExtractContextDate reads the `date:` line of a <runtime-context> block.
func ExtractContextDate(text string) string {
	m := runtimeDateRE.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// AppendRuntimeContext appends today's <runtime-context> block. When the
// session's previous block carried a different local date, it first injects a
// one-shot <system-reminder> naming the new date, so long-running sessions that
// cross midnight do not silently act on yesterday's date — and the frozen
// system prefix is never rewritten (issue 0205 date-rollover tail).
func AppendRuntimeContext(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID, dyn, today string) error {
	if dyn == "" {
		return nil
	}
	if prev := lastContextDate(sess, conv); prev != "" && prev != today {
		rem := fmt.Sprintf("<system-reminder>The local date has changed from %s to %s. Use %s for relative dates.</system-reminder>", prev, today, today)
		if _, err := sess.AppendUserMessage(ctx, conv, message.ItemUser{
			SyntheticReason: message.SyntheticSystemReminder,
			Content:         []message.Content{{Type: "text", Text: rem}},
		}); err != nil {
			return err
		}
	}
	text := dyn
	if ExtractContextDate(text) == "" {
		if strings.Contains(text, "</runtime-context>") {
			text = strings.Replace(text, "</runtime-context>", "date: "+today+"\n</runtime-context>", 1)
		} else {
			text = strings.TrimRight(text, "\n") + "\ndate: " + today
		}
	}
	_, err := sess.AppendUserMessage(ctx, conv, message.ItemUser{
		ID:              wfdurable.RuntimeContextID,
		SyntheticReason: message.SyntheticRuntimeContext,
		Content:         []message.Content{{Type: "text", Text: text}},
	})
	return err
}

func lastContextDate(sess *wfdurable.Session, conv wfdurable.ConversationID) string {
	entries := sess.Entries(conv)
	for i := len(entries) - 1; i >= 0; i-- {
		for _, m := range entries[i].Model {
			if u, ok := m.(message.ItemUser); ok && u.ID == wfdurable.RuntimeContextID {
				for _, c := range u.Content {
					if d := ExtractContextDate(c.Text); d != "" {
						return d
					}
				}
			}
		}
	}
	return ""
}
