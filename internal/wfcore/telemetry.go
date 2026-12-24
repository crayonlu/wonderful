package wfcore

import (
	"strconv"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// TelemetrySink records spans and counters. It is intentionally narrow: no
// method takes a prompt, tool argument, file body or output, so a caller cannot
// leak content through it (issue 0003).
type TelemetrySink interface {
	Tool(session, turn string, tool string, d time.Duration, ok bool)
	LLM(session, turn string, d time.Duration, u Usage)
	Turn(session, turn string, d time.Duration, reason ExitKind)
}

// TelemetrySinkFor returns the sink attached to a turn context, or nil.
func TelemetrySinkFor(cx *TurnCtx) TelemetrySink {
	if cx == nil {
		return nil
	}
	return cx.Telemetry
}

// TurnID is the stable id of one turn inside a session.
func TurnID(chain ChainID, gen message.Generation) string {
	return string(chain) + "@" + strconv.Itoa(int(gen))
}
