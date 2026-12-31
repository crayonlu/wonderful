package wfcore

import "github.com/crayonlu/wonderful/internal/wfcore/message"

// ThinkingDelta is one live reasoning chunk. It is never written to the session
// log; the durable assistant block still stores the aggregated reasoning text
// (issue 0863).
type ThinkingDelta struct {
	Gen  message.Generation
	Text string
}

func (ThinkingDelta) agentEvent() {}
