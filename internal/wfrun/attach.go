package wfrun

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfattach"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// userMessage builds the user item, ingesting attachments. A rejected
// attachment becomes a visible placeholder line; it is never dropped silently.
func userMessage(ctx context.Context, running *wfcore.Running, req wfcli.HeadlessRequest) (message.ItemUser, error) {
	text := req.Prompt
	msg := message.ItemUser{Gen: 1, Content: []message.Content{{Type: "text", Text: text}}}
	if len(req.Attachments) == 0 {
		return msg, nil
	}
	a := attacher(running)
	if a == nil {
		msg.Content = append(msg.Content, message.Content{Type: "text",
			Text: "\n[attachments ignored: attach.image is not enabled]"})
		return msg, nil
	}
	pages, err := wfattach.ParsePageRange(req.PdfPages)
	if err != nil {
		return msg, err
	}
	max := a.Config().MaxImagesPerMsg
	var notes []string
	for _, path := range req.Attachments {
		refs, err := a.Ingest(ctx, path, pages)
		if err != nil {
			notes = append(notes, a.Placeholder(path, reasonOf(err)))
			continue
		}
		for _, ref := range refs {
			if len(msg.Attachments) >= max {
				notes = append(notes, fmt.Sprintf("[attachment omitted: %s (max %d images per message)]", path, max))
				break
			}
			msg.Attachments = append(msg.Attachments, ref)
		}
	}
	if len(notes) > 0 {
		msg.Content = append(msg.Content, message.Content{Type: "text", Text: "\n" + strings.Join(notes, "\n")})
	}
	return msg, nil
}

func attacher(running *wfcore.Running) *wfattach.Attacher {
	cx := running.Ctx(wfattach.PluginID)
	if cx == nil {
		return nil
	}
	a, _ := wfcore.Get[*wfattach.Attacher](cx)
	return a
}

// reasonOf turns a WFError op into a short placeholder reason.
func reasonOf(err error) string {
	var we *wfcore.WFError
	if errors.As(err, &we) {
		return strings.TrimPrefix(we.Op, "attach_")
	}
	return "rejected"
}
