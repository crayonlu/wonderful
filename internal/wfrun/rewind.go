package wfrun

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfrewind"
)

// checkpoint snapshots the worktree for a user turn when auto_checkpoint is on.
// A snapshot failure is reported but never blocks the turn: the run can proceed
// without rewind points.
func checkpoint(ctx context.Context, running *wfcore.Running, userEntryID uint64) error {
	cx := running.Ctx(wfrewind.PluginID)
	if cx == nil {
		return nil
	}
	s, ok := wfcore.Get[*wfrewind.Store](cx)
	if !ok || s == nil {
		return nil
	}
	_, err := s.Checkpoint(ctx, userEntryID)
	return err
}
