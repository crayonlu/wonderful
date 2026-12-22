package wfteam

import "github.com/crayonlu/wonderful/internal/wfcore"

// RegisterToolsForTest exposes the team_task_* registration to the test tree.
func RegisterToolsForTest(reg wfcore.ToolRegistrar, b *Board, d *Durable) error {
	return registerTools(reg, b, d)
}
