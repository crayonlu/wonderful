package wfengine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func reminderText(u message.ItemUser) string {
	var b strings.Builder
	for _, c := range u.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func (e *Engine) RunTurn(ctx context.Context, cx *wfcore.TurnCtx) (*wfcore.TurnOutcome, error) {
	if cx == nil {
		return nil, fmt.Errorf("engine: nil TurnCtx")
	}
	e.resolve()
	if e.provider == nil {
		return nil, fmt.Errorf("engine: no Provider configured")
	}
	chain := cx.Chain
	if chain == "" {
		chain = "default"
	}
	r := e.runFor(chain)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return nil, &wfcore.WFError{Code: wfcore.WF9005, Op: "chain_already_running",
			Msg: "chain " + string(chain) + " already has a running turn"}
	}
	r.running = true
	r.cancel = cancel
	r.interrupted = false
	r.cause = wfcore.Cause{}
	r.guard = map[string]int{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		r.mu.Unlock()
	}()

	if cx.Live != nil {
		cx.Live.RunStarted()
	}
	msgs := cloneMessages(cx.Messages)
	gen := message.Generation(1)
	if cx.Log != nil {
		if err := cx.Log.Recover(); err != nil {
			return nil, err
		}
		derived, err := cx.Log.Messages()
		if err != nil {
			return nil, err
		}
		msgs = derived
		if g := cx.Log.NextGeneration(); g > 0 {
			gen = g
		}
	}
	endRecorded := false
	started := time.Now()
	recordEnd := func(reason wfcore.ExitReason) {
		if cx.Telemetry != nil && !endRecorded {
			cx.Telemetry.Turn(cx.SessionID, wfcore.TurnID(chain, gen), time.Since(started), reason.Kind)
		}
		if cx.Log == nil || endRecorded {
			return
		}
		_ = cx.Log.RecordTurnEnd(gen, reason)
		if cx.Live != nil {
			cx.Live.TurnEnded(gen, reason)
		}
		endRecorded = true
	}
	maxTurns := cx.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 100
	}
	var usage wfcore.Usage

	steps := 0
	emptyRecoveries := 0
	truncRecoveries := 0
	for turnNo := 0; ; turnNo++ {
		if turnNo >= maxTurns {
			return exit(chain, gen, wfcore.ExitMaxTurns, usage), nil
		}
		endRecorded = false
		emptyRecoveries = 0
		truncRecoveries = 0
		r.transition(StateTurnStart)
		e.emit(Event{Type: EventTurnStarted, Chain: chain, Generation: gen})
		step := 0
		follow := false
		for {
			step++
			steps++
			if steps > maxTurns {
				r.transition(StateTurnEnd)
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
					Reason: wfcore.ExitReason{Kind: wfcore.ExitMaxTurns}, Messages: msgs})
				recordEnd(wfcore.ExitReason{Kind: wfcore.ExitMaxTurns})
				return exit(chain, gen, wfcore.ExitMaxTurns, usage), nil
			}
			r.transition(StateRequest)
			e.emit(Event{Type: EventStepStarted, Chain: chain, Generation: gen, Step: step})
			compacted, cerr := e.maybeCompact(runCtx, cx, msgs, gen)
			if cerr != nil {
				return nil, cerr
			}
			msgs = compacted
			if err := e.meterGate(runCtx, cx, msgs); err != nil {
				return nil, err
			}
			assistant, calls, reqUsage, err := e.request(runCtx, cx, msgs, gen)
			usage = addUsage(usage, reqUsage)
			if err != nil {
				if r.wasInterrupted() {
					e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
						Reason: wfcore.ExitReason{Kind: wfcore.ExitInterrupted}, Messages: msgs})
					recordEnd(wfcore.ExitReason{Kind: wfcore.ExitInterrupted})
					return exit(chain, gen, wfcore.ExitInterrupted, usage), nil
				}
				return nil, err
			}
			blankNoCalls := len(calls) == 0 && isBlankAssistant(assistant)
			if !blankNoCalls {
				if cx.Log != nil {
					if err := cx.Log.RecordAssistant(gen, assistant, calls); err != nil {
						return nil, err
					}
				}
				msgs = append(msgs, assistant)
				for _, c := range calls {
					msgs = append(msgs, c)
				}
			}
			if len(calls) == 0 {
				r.transition(StateTurnEnd)
				// A length stop is a half-written answer (or reasoning that
				// exhausted the output budget before emitting visible text).
				// Recover in-loop so the model can finish, and only report
				// truncated after the recovery budget is spent.
				if assistant.Stop == message.StopLength {
					canRecover := truncRecoveries < maxTruncRecoveries && (!blankNoCalls || emptyRecoveries < maxEmptyRecoveries)
					if canRecover {
						text := truncRecoveryText
						if blankNoCalls {
							text = truncBlankRecoveryText
						}
						if !hasTailRecoveryReminder(msgs) {
							u, ierr := injectReminder(cx, gen, "trunc-continue", text)
							if ierr != nil {
								return nil, ierr
							}
							msgs = append(msgs, u)
						}
						truncRecoveries++
						if blankNoCalls {
							emptyRecoveries++
						}
						continue
					}
					e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
						Reason: wfcore.ExitReason{Kind: wfcore.ExitTruncated}, Messages: msgs})
					recordEnd(wfcore.ExitReason{Kind: wfcore.ExitTruncated})
					r.transition(StateIdle)
					return exit(chain, gen, wfcore.ExitTruncated, usage), nil
				}
				if assistant.Stop == message.StopError || assistant.Stop == message.StopAborted {
					kind := wfcore.ExitError
					if assistant.Stop == message.StopAborted {
						kind = wfcore.ExitInterrupted
					}
					e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
						Reason: wfcore.ExitReason{Kind: kind}, Messages: msgs})
					recordEnd(wfcore.ExitReason{Kind: kind})
					r.transition(StateIdle)
					return exit(chain, gen, kind, usage), nil
				}
				// Empty / reasoning-only / tool_use-without-calls would
				// otherwise look like a successful stop and stall the session.
				if blankNoCalls || assistant.Stop == message.StopToolUse {
					if emptyRecoveries < maxEmptyRecoveries {
						text := emptyRecoveryText
						id := "empty-continue"
						if assistant.Stop == message.StopToolUse {
							text = toolUseNoCallText
							id = "tooluse-continue"
						}
						if !hasTailRecoveryReminder(msgs) {
							u, ierr := injectReminder(cx, gen, id, text)
							if ierr != nil {
								return nil, ierr
							}
							msgs = append(msgs, u)
						}
						emptyRecoveries++
						continue
					}
					e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
						Reason: wfcore.ExitReason{Kind: wfcore.ExitError}, Messages: msgs})
					recordEnd(wfcore.ExitReason{Kind: wfcore.ExitError})
					r.transition(StateIdle)
					return exit(chain, gen, wfcore.ExitError, usage), nil
				}
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
					Reason: wfcore.ExitReason{Kind: wfcore.ExitStop}, Messages: msgs})
				recordEnd(wfcore.ExitReason{Kind: wfcore.ExitStop})
				if fups := r.takeFollowUp(e.cfg.FollowUpMode); len(fups) > 0 {
					r.transition(StateFollowUp)
					msgs = append(msgs, setGeneration(fups, gen)...)
					gen++
					follow = true
					break
				}
				// TodoGate (grok parity): ending with plain text while todos are
				// still open nudges the model back into work, capped per turn.
				if cx.TodoGate != nil {
					if nudge, ok := cx.TodoGate.Nudge(); ok && nudge != "" {
						u, ierr := injectReminder(cx, gen, "todo-nudge", nudge)
						if ierr != nil {
							return nil, ierr
						}
						msgs = append(msgs, u)
						r.transition(StateTurnEnd)
						continue
					}
				}
				r.transition(StateIdle)
				return exit(chain, gen, wfcore.ExitStop, usage), nil
			}

			r.transition(StateToolBatch)
			var results []message.Message
			var followUps []message.Message
			var interrupted bool
			var stopTurn wfcore.ExitKind
			truncated := truncatedToolBatch(assistant, calls)
			if truncated {
				results = e.truncatedResults(cx, gen, calls)
			} else {
				results, followUps, interrupted, stopTurn = e.runTools(runCtx, cx, gen, calls)
			}
			r.transition(StateTurnEnd)
			fillEmptyToolResults(calls, results)
			if cx.Log != nil {
				trs := make([]message.ItemToolResult, 0, len(results))
				for _, m := range results {
					if tr, ok := m.(message.ItemToolResult); ok {
						trs = append(trs, tr)
					}
				}
				if len(followUps) > 0 {
					// Follow-ups must land in the same durable entry as the
					// results, or a replay would send a different request.
					fl, ok := cx.Log.(wfcore.FollowUpLogger)
					if !ok {
						return nil, &wfcore.WFError{Code: wfcore.WF7003, Op: "follow_up_unlogged",
							Msg:  "the turn log cannot persist tool follow-ups",
							Hint: "the configured session store must implement wfcore.FollowUpLogger"}
					}
					if err := fl.RecordToolResultsWithFollowUps(gen, trs, followUps); err != nil {
						return nil, err
					}
				} else if err := cx.Log.RecordToolResults(gen, trs); err != nil {
					return nil, err
				}
			}
			e.emitToolsFinished(cx, gen, calls, results)
			msgs = append(msgs, results...)
			// A tool may append follow-up messages (grok's follow_ups): they
			// ride immediately after its result, before the next request.
			msgs = append(msgs, followUps...)
			if stopTurn != "" {
				r.transition(StateTurnEnd)
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
					Reason: wfcore.ExitReason{Kind: stopTurn}, Messages: msgs})
				recordEnd(wfcore.ExitReason{Kind: stopTurn})
				return exit(chain, gen, stopTurn, usage), nil
			}
			if interrupted {
				r.transition(StateInterrupted)
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
					Reason: wfcore.ExitReason{Kind: wfcore.ExitInterrupted}, Messages: msgs})
				recordEnd(wfcore.ExitReason{Kind: wfcore.ExitInterrupted})
				return exit(chain, gen, wfcore.ExitInterrupted, usage), nil
			}
			if truncated {
				// Truncated tool batches already returned WF3006 results without
				// executing tools: bound retries by the truncation budget rather
				// than stacking a duplicate WF9001 guard reminder or looping.
				if truncRecoveries >= maxTruncRecoveries {
					e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
						Reason: wfcore.ExitReason{Kind: wfcore.ExitTruncated}, Messages: msgs})
					recordEnd(wfcore.ExitReason{Kind: wfcore.ExitTruncated})
					r.transition(StateIdle)
					return exit(chain, gen, wfcore.ExitTruncated, usage), nil
				}
				truncRecoveries++
			} else if reason, reminder := e.guard(r, calls, results, gen); reason != nil {
				r.transition(StatePaused)
				e.emit(Event{Type: EventGuardWarning, Chain: chain, Generation: gen, Step: step, Reason: *reason, Messages: msgs})
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step, Reason: *reason, Messages: msgs})
				recordEnd(*reason)
				return exit(chain, gen, reason.Kind, usage), nil
			} else if reminder != nil {
				if u, ok := reminder.(message.ItemUser); ok && cx.Log != nil {
					persisted, ierr := injectReminder(cx, gen, string(u.ID), reminderText(u))
					if ierr != nil {
						return nil, ierr
					}
					reminder = persisted
				}
				msgs = append(msgs, reminder)
				e.emit(Event{Type: EventGuardWarning, Chain: chain, Generation: gen, Step: step, Reason: wfcore.ExitReason{Kind: wfcore.ExitError, Code: wfcore.WF9001}})
			}

			// Steer is injected exactly after the tool batch and before the next request.
			if st := r.takeSteer(e.cfg.SteerMode); len(st) > 0 {
				msgs = append(msgs, setGeneration(st, gen)...)
			}
		}
		if !follow {
			break
		}
	}
	return exit(chain, gen, wfcore.ExitStop, usage), nil
}

// maybeCompact runs the compactor before a request. A committed compaction is
// written to the log and the view is re-derived from it, so a restart sees the
// same context.
func (e *Engine) maybeCompact(ctx context.Context, cx *wfcore.TurnCtx, msgs []message.Message, gen message.Generation) ([]message.Message, error) {
	if cx.Compactor == nil {
		return msgs, nil
	}
	// A PreCompact hook may refuse: the context is then sent as-is and no
	// PostCompact fires (0601 invariant 2).
	if cx.CompactHook != nil {
		if allow, _ := cx.CompactHook.PreCompact(ctx); !allow {
			return msgs, nil
		}
	}
	out, err := cx.Compactor.Compact(ctx, msgs)
	if err != nil {
		// Only "cannot fit the window" is fatal; a missing cut point or a
		// tripped breaker leaves the request to the provider, but the fallback
		// must be observable to stream consumers instead of silent.
		if wfcore.CodeOf(err) == wfcore.WF4203 {
			return msgs, err
		}
		e.reportCompactFallback(ctx, err)
		return msgs, nil
	}
	if out == nil {
		return msgs, nil
	}
	if out.Event != nil && cx.Log != nil {
		if err := cx.Log.RecordCompaction(gen, *out.Event); err != nil {
			// Persisting compaction failed: do not send an unpersisted summary
			// view, and never drop the failure silently.
			e.reportCompactFallback(ctx, err)
			return msgs, nil
		}
		if cx.CompactHook != nil {
			cx.CompactHook.PostCompact(ctx)
		}
		// The anchor stays usable: Projected reprices the smaller surface as a
		// signed delta. The cache, however, is rebuilt, so attribute the next
		// miss to the compaction.
		if cx.Meter != nil {
			cx.Meter.NoteCompaction()
		}
		if derived, derr := cx.Log.Messages(); derr == nil {
			return derived, nil
		} else {
			e.reportCompactFallback(ctx, derr)
		}
	} else if cx.CompactHook != nil {
		cx.CompactHook.PostCompact(ctx)
	}
	if len(out.Messages) > 0 {
		return out.Messages, nil
	}
	return msgs, nil
}

// reportCompactFallback surfaces a non-fatal compaction failure to the stream
// consumer as an ErrorEvent carrying its typed code.
func (e *Engine) reportCompactFallback(ctx context.Context, err error) {
	if e.agentSink == nil {
		return
	}
	code := wfcore.CodeOf(err)
	if code == "" {
		code = wfcore.WF9006
	}
	_ = e.agentSink.OnAgent(ctx, wfcore.ErrorEvent{Code: code})
}

func exit(chain wfcore.ChainID, gen message.Generation, kind wfcore.ExitKind, usage wfcore.Usage) *wfcore.TurnOutcome {
	return &wfcore.TurnOutcome{Chain: chain, Generation: gen, Reason: wfcore.ExitReason{Kind: kind}, Usage: usage}
}

// meterGate enforces the budget and emits context waterline warnings before a
// request. The projection is an estimate and never touches the account.
func (e *Engine) meterGate(ctx context.Context, cx *wfcore.TurnCtx, msgs []message.Message) error {
	if cx.Meter == nil {
		return nil
	}
	if err := cx.Meter.Budget(ctx); err != nil {
		return err
	}
	p := cx.Meter.Projected(msgs, cx.Model)
	// Near the window, ask the provider for an exact prompt count. A failed
	// count is not fatal: the calibrated estimate remains the fallback.
	if cx.Counter != nil && cx.Meter.WantsExact(p) {
		if n, err := cx.Counter.CountTokens(ctx, cx.Model, cx.System, msgs); err == nil && n > 0 {
			p = cx.Meter.Prime(n, cx.Model)
		}
	}
	for _, w := range cx.Meter.Warnings(p) {
		if e.agentSink != nil {
			_ = e.agentSink.OnAgent(ctx, wfcore.ContextUsageWarn{Percent: w.Percent, Tokens: w.Tokens, Window: w.Window})
		}
	}
	return nil
}

// observeUsage records authoritative provider usage. Accounting failures must
// not lose a completed model response, so they surface as an error event.
func (e *Engine) observeUsage(ctx context.Context, cx *wfcore.TurnCtx, u wfcore.Usage) {
	if cx.Meter == nil || u == (wfcore.Usage{}) {
		return
	}
	if err := cx.Meter.Observe(ctx, wfcore.UsageObservation{Model: cx.Model, Usage: u, MainLoop: true}); err != nil {
		if e.agentSink != nil {
			_ = e.agentSink.OnAgent(ctx, wfcore.ErrorEvent{Code: wfcore.CodeOf(err)})
		}
	}
}

// request calls the Provider once and aggregates the assistant/tool stream.
func (e *Engine) request(ctx context.Context, cx *wfcore.TurnCtx, msgs []message.Message, gen message.Generation) (message.ItemAssistant, []message.ItemToolCall, wfcore.Usage, error) {
	req := &wfcore.Request{
		Model: cx.Model, System: cx.System, Messages: msgs, MaxRetries: cx.Retries,
		ReasoningEffort: cx.Effort,
	}
	if cat, ok := e.registry.(wfcore.ToolCatalog); ok {
		// Native tool declarations go on the wire request. Only expose them on
		// the provider request; the executor still runs against e.registry.
		if tools := cat.Catalog(); len(tools) > 0 {
			req.Tools = tools
		}
	}
	if cx.ModelHook != nil {
		if err := cx.ModelHook.PreModelRequest(ctx, req); err != nil {
			return message.ItemAssistant{}, nil, wfcore.Usage{}, err
		}
	}
	if cx.OnRequest != nil {
		cx.OnRequest(req)
	}
	llmStart := time.Now()
	stream, err := e.provider.Stream(ctx, req)
	if err != nil {
		return message.ItemAssistant{}, nil, wfcore.Usage{}, err
	}
	if cx.Live != nil {
		cx.Live.GenerationStarted(gen)
	}
	var textB, reasoningB strings.Builder
	var calls []message.ItemToolCall
	var finish message.StopReason
	var usage wfcore.Usage
	for {
		d, ok, err := stream.Next()
		if err != nil {
			e.observeUsage(ctx, cx, usage)
			return message.ItemAssistant{}, nil, usage, err
		}
		if !ok {
			break
		}
		if d.Usage != nil {
			usage = addUsage(usage, *d.Usage)
		}
		textB.WriteString(d.Text)
		reasoningB.WriteString(d.Reasoning)
		if d.Reasoning != "" && e.agentSink != nil {
			// Reasoning is a first-class live stream (issue 0863); the durable
			// assistant block still stores the aggregated text at commit.
			_ = e.agentSink.OnAgent(ctx, wfcore.ThinkingDelta{Gen: gen, Text: d.Reasoning})
		}
		if d.Text != "" && e.agentSink != nil {
			// Streaming consumers need every delta; the turn-finished event only
			// carries the aggregated message.
			_ = e.agentSink.OnAgent(ctx, wfcore.TextDelta{Gen: gen, Text: d.Text})
		}
		if cx.Live != nil && d.Text != "" {
			cx.Live.AssistantDelta(gen, textB.String())
		}
		if d.ToolCall != nil {
			tc := *d.ToolCall
			tc.Gen = gen
			calls = append(calls, tc)
		}
		if d.FinishReason != "" {
			finish = d.FinishReason
		}
	}
	text, reasoning := textB.String(), reasoningB.String()
	asst := message.ItemAssistant{Content: []message.AssistantBlock{}, Stop: finish, Gen: gen}
	if text != "" {
		asst.Content = append(asst.Content, message.AssistantBlock{Type: "text", Text: text})
	}
	if reasoning != "" {
		asst.Content = append(asst.Content, message.AssistantBlock{Type: "reasoning", Text: reasoning})
	}
	if cx.Live != nil {
		cx.Live.AssistantCommitted(gen, text)
	}
	e.observeUsage(ctx, cx, usage)
	if cx.Telemetry != nil {
		cx.Telemetry.LLM(cx.SessionID, wfcore.TurnID(cx.Chain, gen), time.Since(llmStart), usage)
	}
	if cx.ModelHook != nil {
		cx.ModelHook.PostModelResponse(ctx, req)
	}
	return asst, calls, usage, nil
}

// addUsage sums provider usage across the requests of one turn.
func addUsage(a, b wfcore.Usage) wfcore.Usage {
	return wfcore.Usage{
		InputTokens:      a.InputTokens + b.InputTokens,
		OutputTokens:     a.OutputTokens + b.OutputTokens,
		TotalTokens:      a.TotalTokens + b.TotalTokens,
		ReasoningTokens:  a.ReasoningTokens + b.ReasoningTokens,
		CacheReadTokens:  a.CacheReadTokens + b.CacheReadTokens,
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
	}
}

// runTools executes all calls concurrently but returns results in call order.
