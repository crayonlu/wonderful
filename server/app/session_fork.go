package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Fork copies srcID's durable log to a newly allocated session id and loads
// the destination runtime with the source cwd and title.
func (r *SessionRegistry) Fork(ctx context.Context, srcID string) (string, error) {
	if srcID == "" {
		return "", RPCError(-32602, "WF8102", "session.fork", "sessionId is required")
	}
	if !isValidSessionID(srcID) {
		return "", RPCError(-32602, "WF4100", "session.fork", "invalid sessionId format")
	}
	if _, err := os.Stat(filepath.Join(r.sessionDir, srcID+".db")); err != nil {
		return "", RPCError(-32602, "WF4100", "session.fork", "unknown session "+srcID)
	}

	if drv, ok := r.Driver(srcID); ok {
		if sess := controlSessionOf(drv); sess != nil {
			if err := sess.Flush(ctx); err != nil {
				return "", err
			}
		}
	}

	dstID := fmt.Sprintf("s-%d-%d", nowMillis(), r.nextID.Add(1))
	mgr, err := wfdurable.OpenManager(r.sessionDir)
	if err != nil {
		return "", err
	}
	forkErr := mgr.Fork(srcID, dstID)
	closeErr := mgr.Close()
	if forkErr != nil {
		return "", forkErr
	}
	if closeErr != nil {
		return "", closeErr
	}

	cwd, title, model := r.Meta(srcID)
	if cwd == "" {
		var diskTitle, diskModel string
		cwd, diskTitle, diskModel, _ = r.ReadDiskInfo(srcID)
		if title == "" {
			title = diskTitle
		}
		if model == "" {
			model = diskModel
		}
	}
	if _, err := r.ensureRuntime(ctx, dstID, cwd, title, model, false); err != nil {
		return "", err
	}
	return dstID, nil
}
