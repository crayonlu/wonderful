package wftask

import (
	"context"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Observer implements wfcore.TurnLive: it keeps the wf.live document current and
// creates a task record per generation and per tool call.
type Observer struct {
	M    *Manager
	Conv wfdurable.ConversationID

	mu        sync.Mutex
	genTask   string
	toolTasks map[string]string
	live      LiveState
}

// NewObserver binds an observer to a task Manager and conversation.
func NewObserver(m *Manager, conv wfdurable.ConversationID) *Observer {
	return &Observer{M: m, Conv: conv, toolTasks: map[string]string{}}
}

func (o *Observer) save() { _ = o.M.SetLive(context.Background(), o.Conv, o.live) }

// RunStarted implements wfcore.TurnLive.
func (o *Observer) RunStarted() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.live.Run = &RunState{StartedAt: time.Now().UnixNano()}
	o.save()
}

// GenerationStarted implements wfcore.TurnLive.
func (o *Observer) GenerationStarted(gen message.Generation) {
	o.mu.Lock()
	defer o.mu.Unlock()
	id, _ := o.M.Create(o.Conv, "", o.Conv, KindGeneration, "request")
	o.genTask = id
	o.live.Generation = &GenerationState{TaskID: id}
	o.save()
}

// AssistantDelta implements wfcore.TurnLive.
func (o *Observer) AssistantDelta(gen message.Generation, text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.live.Generation == nil {
		o.live.Generation = &GenerationState{TaskID: o.genTask}
	}
	o.live.Generation.Partial = text
	o.save()
}

// AssistantCommitted implements wfcore.TurnLive.
func (o *Observer) AssistantCommitted(gen message.Generation, text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.genTask != "" {
		_ = o.M.Complete(o.genTask)
		o.genTask = ""
	}
	if o.live.Generation != nil {
		o.live.Generation.Partial = ""
	}
	o.save()
}

// ToolStarted implements wfcore.TurnLive.
func (o *Observer) ToolStarted(gen message.Generation, call message.ItemToolCall) {
	o.mu.Lock()
	defer o.mu.Unlock()
	id, _ := o.M.Create(o.Conv, "", o.Conv, KindTool, "call")
	o.toolTasks[string(call.ID)] = id
	if o.live.Tools == nil {
		o.live.Tools = map[string]*ToolSlot{}
	}
	o.live.Tools[string(call.ID)] = &ToolSlot{ID: string(call.ID), Status: "running"}
	o.save()
}

// ToolFinished implements wfcore.TurnLive.
func (o *Observer) ToolFinished(gen message.Generation, call message.ItemToolCall, isError bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if id := o.toolTasks[string(call.ID)]; id != "" {
		if isError {
			_ = o.M.Fail(id, "error")
		} else {
			_ = o.M.Complete(id)
		}
		delete(o.toolTasks, string(call.ID))
	}
	if o.live.Tools != nil {
		slot := o.live.Tools[string(call.ID)]
		if slot == nil {
			slot = &ToolSlot{ID: string(call.ID)}
			o.live.Tools[string(call.ID)] = slot
		}
		if isError {
			slot.Status = "error"
		} else {
			slot.Status = "done"
		}
	}
	o.save()
}

// TurnEnded implements wfcore.TurnLive.
func (o *Observer) TurnEnded(gen message.Generation, reason wfcore.ExitReason) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.live.Run = nil
	if reason.Kind != "" && reason.Kind != wfcore.ExitStop {
		o.live.RunFailure = string(reason.Kind)
	} else {
		o.live.RunFailure = ""
	}
	o.save()
}
