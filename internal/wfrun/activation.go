package wfrun

import (
	"context"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// toolActivationPersistence names the registry methods for durable activation.
type toolActivation interface {
	RestoreActivated([]string)
	SetActivationHook(func([]string))
}

// wireToolActivation persists retrieved (activated) tools in the session's
// `wf.tools` document and restores them on the next run, so a resumed session
// does not have to search for the same tools again (issue 1101 activation tail).
func wireToolActivation(ctx context.Context, running *wfcore.Running, sess *wfdurable.Session) {
	cx := running.Ctx(wftool.PluginID)
	if cx == nil {
		return
	}
	treg, ok := wfcore.Get[wfcore.ToolRegistry](cx)
	if !ok {
		return
	}
	reg, ok := treg.(toolActivation)
	if !ok {
		return
	}
	if d, ok := sess.Document(wfdurable.RootConversationID, "wf.tools"); ok {
		var doc struct {
			Activated []string `json:"activated"`
		}
		if err := json.Unmarshal(d.Value, &doc); err == nil && len(doc.Activated) > 0 {
			reg.RestoreActivated(doc.Activated)
		}
	}
	reg.SetActivationHook(func(names []string) {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, _ = sess.Commit(cctx, func(tx *wfdurable.Tx) error {
			return tx.PutDocument(wfdurable.RootConversationID, "wf.tools", 1, map[string]any{"activated": names})
		})
	})
}
