package wfengine

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func (r *runState) transition(to State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = to
}

func (r *runState) wasInterrupted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.interrupted
}

func (r *runState) takeSteer(mode QueueMode) []message.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steer) == 0 {
		return nil
	}
	n := len(r.steer)
	if mode == ModeOneAtATime {
		n = 1
	}
	out := append([]message.Message{}, r.steer[:n]...)
	r.steer = r.steer[n:]
	return out
}

func (r *runState) takeFollowUp(mode QueueMode) []message.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.follow) == 0 {
		return nil
	}
	n := len(r.follow)
	if mode == ModeOneAtATime {
		n = 1
	}
	out := append([]message.Message{}, r.follow[:n]...)
	r.follow = r.follow[n:]
	return out
}

// Steer queues items for injection after the current tool batch.
func (e *Engine) Steer(_ context.Context, chain wfcore.ChainID, items []message.Message) error {
	r := e.lookupRun(chain)
	if r == nil {
		return &wfcore.WFError{Code: wfcore.WF9004, Op: "unknown_chain", Msg: "unknown chain " + string(chain)}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steer = append(r.steer, items...)
	return nil
}

// FollowUp queues items for after the current turn's final answer.
func (e *Engine) FollowUp(_ context.Context, chain wfcore.ChainID, items []message.Message) error {
	r := e.lookupRun(chain)
	if r == nil {
		return &wfcore.WFError{Code: wfcore.WF9004, Op: "unknown_chain", Msg: "unknown chain " + string(chain)}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.follow = append(r.follow, items...)
	return nil
}

// Interrupt cancels the in-flight provider/tool work and closes the run.
func (e *Engine) Interrupt(_ context.Context, chain wfcore.ChainID, cause wfcore.Cause) error {
	r := e.lookupRun(chain)
	if r == nil {
		return &wfcore.WFError{Code: wfcore.WF9004, Op: "unknown_chain", Msg: "unknown chain " + string(chain)}
	}
	r.mu.Lock()
	r.interrupted = true
	r.state = StateInterrupted
	r.cause = cause
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}
