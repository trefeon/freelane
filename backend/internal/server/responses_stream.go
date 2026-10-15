package server

// Responses streaming translation: relayResponsesStream converts the upstream
// chat SSE stream into Responses SSE events (response.created ->
// response.completed, output_item add/delta/done) with streaming XML tool-call
// handling, and relayResponsesJSON drains the non-streaming path into one
// completed Responses object.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"freelane/backend/internal/convert"
	"freelane/backend/internal/phasetiming"
	"io"
	"net/http"
	"strings"
	"time"
)

// responsesItem is one output item being assembled during stream relay:
// either a message (text), a reasoning item or a function_call.
type responsesItem struct {
	id          string
	kind        string // "message" | "reasoning" | "function_call"
	outputIndex int
	callID      string
	name        string
	text        string
	args        strings.Builder
	contentIdx  int
	started     bool
	// announced marks the live output_item.added already sent.
	announced bool
	// dropped marks a call that never resolved a dispatchable identity
	// (no name): excluded from the terminal done-event walk + completed
	// output.
	dropped bool
}

// announceResponsesItem sends the live output_item.added for a
// function_call item once.
func announceResponsesItem(send func(string, any), item *responsesItem) {
	if item.announced {
		return
	}
	item.announced = true
	send("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": item.outputIndex, "item": map[string]any{"id": item.id, "type": "function_call", "status": "in_progress", "call_id": "", "name": "", "arguments": ""}})
}

// responsesStreamState tracks the relayed output items.
type responsesStreamState struct {
	items       []*responsesItem
	nextIndex   int
	toolByUpIdx map[int]*responsesItem
	model       string
	usage       any
	// finishReason is the last upstream finish_reason seen (recorded in
	// accumulateResponsesChunk); the terminal response status keys on it
	// ("length" → incomplete/max_output_tokens, everything else completed).
	finishReason string
	// toolMap restores the client's own tool names: the request legalized
	// names the upstream grammar cannot carry, so function_call items must
	// carry the CLIENT's dispatch name.
	toolMap convert.ToolMapper
	// echo carries the client's request parameters for the response
	// skeleton (set from stats.responsesEcho at relay start).
	echo map[string]any
}

// relayResponsesStream translates upstream chat SSE chunks into Responses
// SSE events. On an in-band upstream error chunk it emits response.failed
// with the error attached and stops (the client gets a terminal, parseable
// signal instead of a chat-shaped error frame).
func (s *Server) relayResponsesStream(ctx context.Context, w http.ResponseWriter, r io.Reader, stats *relayStats, chatStart time.Time, model, respID string) {
	flusher, keepalive, lines, lastWrite, ok := newStreamRelay(ctx, w, r)
	if !ok {
		s.logger.Warn("response writer does not support flushing")
		stats.aborted = true
		return
	}
	defer keepalive.Stop()

	createdAt := time.Now().Unix()
	// The response object names the id the client sees (its own requested
	// id on the lane path); only a lane-less direct relay falls back to the
	// upstream echo.
	servedModel := stats.displayModel()
	if servedModel == "" {
		servedModel = model
	}
	st := &responsesStreamState{toolByUpIdx: make(map[int]*responsesItem), model: servedModel, toolMap: stats.toolMap, echo: stats.responsesEcho}
	// send writes one SSE frame. The event name is a separate literal
	// argument (never taken from the payload map) so the event: line is
	// always constant; the payload map keeps its "type" key — OpenAI
	// Responses data frames carry it (conformance contract).
	send := func(event string, ev any) {
		b, _ := json.Marshal(ev)
		_, _ = io.WriteString(w, "event: "+event+"\n")
		_, _ = convert.WriteSSE(w, b)
		// No flush here: the per-chunk tail flushes once (coalesced
		// across the response events one chunk emits), and terminal
		// paths flush explicitly.
	}
	send("response.created", map[string]any{"type": "response.created", "response": responsesBase(model, respID, createdAt, "in_progress", stats.responsesEcho)})
	send("response.in_progress", map[string]any{"type": "response.in_progress", "response": responsesBase(model, respID, createdAt, "in_progress", stats.responsesEcho)})
	flusher.Flush()

	first := true
	// XML tool-call extractor: models such as MiMo/Hermes/Qwen emit tool
	// calls as XML/JSON text blocks inline in delta.content instead of
	// native delta.tool_calls. One instance per stream; Feed every content
	// delta in order; Flush once before the terminal frame.
	xmlExtractor := &convert.XMLToolCallExtractor{}
	xmlCallIndex := 0 // sequential synthetic tool-call indexes for extracted calls
	lastID := ""

	// flushXMLCalls releases any still-open candidate block at stream end:
	// extracted calls become native tool_calls fragments (with sequential
	// synthetic indexes) and any scrubbed text is relayed as a content
	// delta, so accumulateResponsesChunk creates the items and the terminal
	// frame carries complete output (shared core, issue #245).
	flushXMLCalls := func() {
		ft, frags := drainXMLToolCalls(xmlExtractor, &xmlCallIndex)
		if ft == "" && len(frags) == 0 {
			return
		}
		delta := make(map[string]any, 2)
		if ft != "" {
			delta["content"] = ft
		}
		if len(frags) > 0 {
			delta["tool_calls"] = frags
		}
		id := "chatcmpl-flush"
		if lastID != "" {
			id = lastID
		}
		mdl := ""
		if st.model != "" {
			mdl = st.model
		}
		synthetic := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   mdl,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}},
		}
		s.accumulateResponsesChunk(st, synthetic, send)
	}

	for {
		select {
		case <-ctx.Done():
			stats.aborted = true
			return
		case <-keepalive.C:
			maybeKeepalive(w, flusher, lastWrite, "event: ping\ndata: {\"type\": \"ping\"}\n\n")
		case lc := <-lines:
			if lc.err != nil {
				stats.aborted = true
				if ctx.Err() == nil {
					s.logger.Warn("responses upstream stream error", streamErrorAttrs(ctx, chatStart, stats, lc.err)...)
					flushXMLCalls()
					s.endResponsesStream(w, send, st, model, respID, createdAt, true, map[string]any{
						"type":    "upstream_stream_error",
						"message": "upstream stream error: " + lc.err.Error(),
					})
					flusher.Flush()
				}
				return
			}
			if lc.done {
				flushXMLCalls()
				s.endResponsesStream(w, send, st, model, respID, createdAt, false, nil)
				flusher.Flush()
				return
			}
			clean, chunk, drop := convert.SanitizeChunkMapped(lc.line, s.convertOptions())
			if drop {
				// Dropped upstream lines are never relayed and must not
				// advance the keepalive timer (client sees only real
				// frames — #161).
				recycleLineChunk(lc)
				continue
			}
			// --- XML tool calls embedded in content ---
			// Feed each content delta through the stream extractor: safe text
			// is relayed as-is, extracted calls become native tool_calls
			// fragments with sequential synthetic indexes (existing native
			// indexes stay untouched). accumulateResponsesChunk translates
			// the mutated chunk as usual (shared core, issue #245).
			feedXMLToolCalls(xmlExtractor, chunk, &xmlCallIndex)
			if first {
				first = false
				phasetiming.FromContext(ctx).Since(phasetiming.UpstreamTTFBMS, chatStart)
			}
			if errVal, hasErr := chunk["error"]; hasErr && errVal != nil {
				// In-band upstream failure: mirror the error frame's
				// message/type on the response object and fail the stream.
				var msg, typ string
				if em, ok := errVal.(map[string]any); ok {
					msg, _ = em["message"].(string)
					typ, _ = em["type"].(string)
				} else if es, ok := errVal.(string); ok {
					msg = es
				}
				if msg == "" {
					msg = "upstream error"
				}
				if typ == "" {
					typ = "upstream_error"
				}
				s.endResponsesStream(w, send, st, model, respID, createdAt, true, map[string]any{"message": msg, "type": typ})
				recycleLineChunk(lc)
				flusher.Flush()
				return
			}
			stats.chunks++
			stats.bytes += len(clean)
			if stats.displayModel() == "" {
				// Lane-less relay: trust the upstream echo (it is the only
				// identity available). With a lane, the client-visible id is
				// authoritative — the upstream echo must not override it.
				if m, _ := chunk["model"].(string); m != "" {
					st.model = m
				}
			}
			if id, _ := chunk["id"].(string); id != "" {
				lastID = id
			}
			if usage, ok := chunk["usage"]; ok && usage != nil {
				st.usage = usage
				stats.setUsage(usage) // #122 spend ledger + usage-log split
			}
			s.accumulateResponsesChunk(st, chunk, send)
			// Events buffered above; the line returns to the pool and one
			// coalesced flush covers the chunk's event fan-out.
			recycleLineChunk(lc)
			flushCoalesced(flusher, lines)
		}
	}
}

// endResponsesStream emits the per-item done events and the terminal
// response.completed (or response.failed) event. On the failure path no
// done events are emitted — the items stay in_progress and the terminal
// response.failed carries the error (a failed response must not claim
// completed items).
func (s *Server) endResponsesStream(w http.ResponseWriter, send func(string, any), st *responsesStreamState, model, respID string, createdAt int64, failed bool, errObj map[string]any) {
	if !failed {
		// Ensure at least one output item so output is never empty.
		if len(st.items) == 0 {
			item := &responsesItem{id: "msg_" + randHexString(12), kind: "message", outputIndex: st.nextIndex}
			st.nextIndex++
			st.items = append(st.items, item)
		}
		for _, item := range st.items {
			switch item.kind {
			case "message":
				if !item.started {
					sendResponsesItemAdded(send, item)
				}
				part := map[string]any{"type": "output_text", "text": item.text, "annotations": []any{}}
				send("response.output_text.done", map[string]any{"type": "response.output_text.done", "item_id": item.id, "output_index": item.outputIndex, "content_index": item.contentIdx, "text": item.text})
				send("response.content_part.done", map[string]any{"type": "response.content_part.done", "item_id": item.id, "output_index": item.outputIndex, "content_index": item.contentIdx, "part": part})
				send("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": item.outputIndex, "item": map[string]any{"id": item.id, "type": "message", "status": "completed", "role": "assistant", "content": []any{part}}})
			case "reasoning":
				send("response.reasoning_text.done", map[string]any{"type": "response.reasoning_text.done", "item_id": item.id, "output_index": item.outputIndex, "content_index": item.contentIdx, "text": item.text})
				send("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": item.outputIndex, "item": map[string]any{"id": item.id, "type": "reasoning", "status": "completed", "summary": []any{}, "content": []any{map[string]any{"type": "reasoning_text", "text": item.text}}}})
			case "function_call":
				// Nameless fragments never opened a block: drop them
				// rather than emitting an empty-name call no leg could have
				// dispatched.
				if item.name == "" {
					item.dropped = true
					continue
				}
				// The non-streaming leg synthesizes a call id when the upstream
				// never sent one; mirror it here so every done event and output
				// item carries a stable non-empty identity clients can echo.
				// Deterministic within the turn (respID + output index) so
				// parallel missing-id calls stay distinct yet join the same
				// way on both legs.
				if item.callID == "" {
					item.callID = fmt.Sprintf("call_%s_%d", shortRespID(respID), item.outputIndex)
				}
				// item is: function_call_arguments.delta*,
				// function_call_arguments.done, then output_item.done.
				// The custom_tool_call_input.* pair carries the same
				// fragments under the newer event name (codex consumes it).
				send("response.function_call_arguments.done", map[string]any{"type": "response.function_call_arguments.done", "item_id": item.id, "output_index": item.outputIndex, "call_id": item.callID, "name": item.name, "arguments": item.args.String()})
				send("response.custom_tool_call_input.done", map[string]any{"type": "response.custom_tool_call_input.done", "item_id": item.id, "output_index": item.outputIndex, "input": item.args.String()})
				send("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": item.outputIndex, "item": map[string]any{"id": item.id, "type": "function_call", "status": "completed", "call_id": item.callID, "name": item.name, "arguments": item.args.String()}})
			}
		}
	}
	resp := responsesBase(model, respID, createdAt, "completed", st.echo)
	resp["model"] = st.model
	out := make([]any, 0, len(st.items))
	for _, item := range st.items {
		if item.dropped {
			continue
		}
		switch item.kind {
		case "message":
			out = append(out, map[string]any{
				"id": item.id, "type": "message", "status": "completed", "role": "assistant",
				"content": []any{map[string]any{"type": "output_text", "text": item.text, "annotations": []any{}}},
			})
		case "reasoning":
			out = append(out, map[string]any{
				"id": item.id, "type": "reasoning", "status": "completed",
				"summary": []any{},
				"content": []any{map[string]any{"type": "reasoning_text", "text": item.text}},
			})
		case "function_call":
			out = append(out, map[string]any{
				"id": item.id, "type": "function_call", "status": "completed",
				"call_id": item.callID, "name": item.name, "arguments": item.args.String(),
			})
		}
	}
	resp["output"] = out
	if st.usage != nil {
		resp["usage"] = responsesUsage(st.usage)
	}
	// Upstream "length" means the output was truncated by max_output_tokens:
	// the Responses object must read "incomplete" with the matching
	// incomplete_details (never "completed" — issue #172).
	if !failed && st.finishReason == "length" {
		resp["status"] = "incomplete"
		resp["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	if failed {
		resp["status"] = "failed"
		if errObj != nil {
			resp["error"] = errObj
		}
		send("response.failed", map[string]any{"type": "response.failed", "response": resp})
		return
	}
	send("response.completed", map[string]any{"type": "response.completed", "response": resp})
}

// sendResponsesItemAdded emits the output_item.added + content_part.added
// pair for a message item.
func sendResponsesItemAdded(send func(string, any), item *responsesItem) {
	send("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": item.outputIndex, "item": map[string]any{"id": item.id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}})
	send("response.content_part.added", map[string]any{"type": "response.content_part.added", "item_id": item.id, "output_index": item.outputIndex, "content_index": item.contentIdx, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
}

// accumulateResponsesChunk translates one upstream chat chunk into
// Responses events: text, reasoning and tool-call argument deltas, creating
// output items on first use.
func (s *Server) accumulateResponsesChunk(st *responsesStreamState, chunk map[string]any, send func(string, any)) {
	choices, _ := chunk["choices"].([]any)
	if len(choices) == 0 {
		return
	}
	choice, ok := choices[0].(map[string]any)
	if !ok || choice == nil {
		return
	}
	// Record the upstream finish_reason (before the delta guard: the
	// terminal chunk can carry finish_reason with an empty delta).
	if fr, ok := choice["finish_reason"].(string); ok && fr != "" {
		st.finishReason = fr
	}
	delta, _ := choice["delta"].(map[string]any)
	if delta == nil {
		return
	}
	// Tool-call fragments: one output item per upstream tool index.
	// Join + restore discipline: every decision keys pre-restore on the
	// LEGALIZED wire name recorded on first sight (item.wire); continuation
	// fragments with no name inherit it. The envelope (function_call name)
	// renders from that same IR call via RestoreName — no leg invents names.
	if tcs, ok := delta["tool_calls"].([]any); ok {
		for _, raw := range tcs {
			tc, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			upIdx := 0
			if i, ok := numFloat64(tc["index"]); ok {
				upIdx = int(i)
			}
			item := st.toolByUpIdx[upIdx]
			if item == nil {
				item = &responsesItem{id: "fc_" + randHexString(12), kind: "function_call", outputIndex: st.nextIndex}
				st.nextIndex++
				st.toolByUpIdx[upIdx] = item
				st.items = append(st.items, item)
			}
			if item.dropped {
				continue
			}
			// Dispatch id first: later branches continue past this point for
			// buffered fragments, so capture it before anything can skip it.
			// Stable through relay: first id wins, stragglers never retarget.
			if id, ok := tc["id"].(string); ok && id != "" && item.callID == "" {
				item.callID = id
			}
			if fn, ok := tc["function"].(map[string]any); ok {
				if name, ok := fn["name"].(string); ok && name != "" && item.name == "" {
					item.name = st.toolMap.RestoreName(name)
					announceResponsesItem(send, item)
					// Flush args buffered before the name arrived: they
					// were held (never relayed live with an empty name) so
					// the client assembles them in order.
					if buffered := item.args.String(); buffered != "" {
						send("response.function_call_arguments.delta", responsesArgsDeltaEvent{Delta: buffered, ItemID: item.id, OutputIndex: item.outputIndex, Type: "response.function_call_arguments.delta"})
						send("response.custom_tool_call_input.delta", responsesArgsDeltaEvent{Delta: buffered, ItemID: item.id, OutputIndex: item.outputIndex, Type: "response.custom_tool_call_input.delta"})
					}
				}
				if args, ok := fn["arguments"].(string); ok && args != "" {
					if item.name == "" {
						// Name not yet known: buffer, never relay live with
						// an empty name (no leg invents names). The flush
						// above replays this prefix once the name resolves.
						item.args.WriteString(args)
						continue
					}
					if !item.announced {
						announceResponsesItem(send, item)
					}
					item.args.WriteString(args)
					send("response.function_call_arguments.delta", responsesArgsDeltaEvent{Delta: args, ItemID: item.id, OutputIndex: item.outputIndex, Type: "response.function_call_arguments.delta"})
					// The spec's newer event name for the same fragment: codex
					// consumes custom_tool_call_input.*, legacy clients consume
					// function_call_arguments.* — emit both.
					send("response.custom_tool_call_input.delta", responsesArgsDeltaEvent{Delta: args, ItemID: item.id, OutputIndex: item.outputIndex, Type: "response.custom_tool_call_input.delta"})
				}
			}
		}
	}
	// Reasoning deltas -> response.reasoning_text events: upstream chat
	// reasoning_content (and aliases) is relayed as a first-class reasoning
	// output item (added -> deltas -> done) so clients that consume the
	// reasoning_* event family receive it. The reasoning text NEVER becomes
	// output text.
	if reasoning, ok := firstStringOf(delta, "reasoning_content", "reasoning", "reasoning_text", "thinking"); ok && reasoning != "" {
		var item *responsesItem
		for _, it := range st.items {
			if it.kind == "reasoning" {
				item = it
				break
			}
		}
		if item == nil {
			item = &responsesItem{id: "rs_" + randHexString(12), kind: "reasoning", outputIndex: st.nextIndex}
			st.nextIndex++
			st.items = append(st.items, item)
		}
		if !item.started {
			item.started = true
			send("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": item.outputIndex, "item": map[string]any{"id": item.id, "type": "reasoning", "status": "in_progress", "summary": []any{}}})
		}
		item.text += reasoning
		send("response.reasoning_text.delta", map[string]any{"type": "response.reasoning_text.delta", "item_id": item.id, "output_index": item.outputIndex, "content_index": item.contentIdx, "delta": reasoning})
	}
	// Text deltas.
	if content, ok := delta["content"].(string); ok && content != "" {
		var item *responsesItem
		for _, it := range st.items {
			if it.kind == "message" {
				item = it
				break
			}
		}
		if item == nil {
			item = &responsesItem{id: "msg_" + randHexString(12), kind: "message", outputIndex: st.nextIndex}
			st.nextIndex++
			st.items = append(st.items, item)
		}
		if !item.started {
			item.started = true
			sendResponsesItemAdded(send, item)
		}
		item.text += content
		send("response.output_text.delta", responsesTextDeltaEvent{ContentIndex: item.contentIdx, Delta: content, ItemID: item.id, OutputIndex: item.outputIndex, Type: "response.output_text.delta"})
	}
}

// relayResponsesJSON drains the upstream stream and writes one completed
// Responses object. On any decode/stream error a 502 is returned.
func (s *Server) relayResponsesJSON(ctx context.Context, w http.ResponseWriter, r io.Reader, stats *relayStats, chatStart time.Time, model, respID string) {
	acc := convert.NewAccumulatorOpts(s.convertOptions())
	if err := drainUpstream(ctx, r, acc, stats, chatStart); err != nil {
		stats.aborted = true
		if errors.Is(err, errDrainUpstreamDecode) {
			s.writeJSONError(w, http.StatusBadGateway,
				"failed to decode upstream stream: "+errDrainCause(err), "server_error", "upstream_unavailable", 0)
		} else {
			s.writeJSONError(w, http.StatusBadGateway,
				"upstream stream error: "+errDrainCause(err), "server_error", "upstream_unavailable", 0)
		}
		return
	}
	// Accumulate into a Responses output list.
	var completion map[string]any
	if err := json.Unmarshal(acc.Finish(), &completion); err != nil {
		stats.aborted = true
		s.writeJSONError(w, http.StatusBadGateway,
			"failed to decode upstream stream: "+err.Error(), "server_error", "upstream_unavailable", 0)
		return
	}
	// Restore client tool names: the completion's tool_calls carry
	// legalized wire names; the client dispatches on its own.
	stats.toolMap.FromUpstreamChunk(completion)
	resp := responsesBase(model, respID, time.Now().Unix(), "completed", stats.responsesEcho)
	if want := stats.displayModel(); want != "" {
		// The response names the id the client sees (its own requested id
		// on the lane path), never the raw upstream echo.
		resp["model"] = want
	} else if m, _ := completion["model"].(string); m != "" {
		resp["model"] = m
	}
	out := make([]any, 0, 2)
	choices, _ := completion["choices"].([]any)
	finishReason := ""
	if len(choices) > 0 {
		if choice, ok := choices[0].(map[string]any); ok {
			finishReason, _ = choice["finish_reason"].(string)
			if msg, ok := choice["message"].(map[string]any); ok {
				// Stream/non-stream parity: relay upstream reasoning as a
				// first-class reasoning output item (never output text),
				// mirroring accumulateResponsesChunk's item shape. Emitted
				// first so it precedes the message item like the streaming
				// path's output order.
				if reasoning, ok := firstStringOf(msg, "reasoning_content", "reasoning", "reasoning_text", "thinking"); ok && reasoning != "" {
					out = append(out, map[string]any{
						"id":      "rs_" + randHexString(12),
						"type":    "reasoning",
						"status":  "completed",
						"summary": []any{},
						"content": []any{map[string]any{"type": "reasoning_text", "text": reasoning}},
					})
				}
				text, _ := msg["content"].(string)
				if text != "" {
					item := map[string]any{
						"id": "msg_" + randHexString(12), "type": "message", "status": "completed", "role": "assistant",
						"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
					}
					out = append(out, item)
				}
				if tcs, ok := msg["tool_calls"].([]any); ok {
					for k, raw := range tcs {
						tc, ok := raw.(map[string]any)
						if !ok {
							continue
						}
						fn, _ := tc["function"].(map[string]any)
						name, _ := fn["name"].(string)
						args, _ := fn["arguments"].(string)
						id, _ := tc["id"].(string)
						// Stable upstream ids through relay; deterministic
						// synthesis (respID + position) when the upstream
						// never sent one — same join key on both legs.
						if id == "" {
							id = fmt.Sprintf("call_%s_%d", shortRespID(respID), k)
						}
						out = append(out, map[string]any{
							"id": "fc_" + randHexString(12), "type": "function_call", "status": "completed",
							"call_id": id, "name": name, "arguments": args,
						})
					}
				}
			}
		}
	}
	resp["output"] = out
	// Upstream "length" = truncated by max_output_tokens: mirror the
	// streaming path's incomplete status (issue #172).
	if finishReason == "length" {
		resp["status"] = "incomplete"
		resp["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	if usage, ok := completion["usage"]; ok && usage != nil {
		resp["usage"] = responsesUsage(usage)
		stats.setUsage(usage) // #122 spend ledger + usage-log split
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// shortRespID derives a short deterministic suffix from the Responses id
// for synthesized call_ids. The response id is unique per turn, so its
// tail keeps synthesized siblings distinct within the turn while staying
// stable for the turn's joins.
func shortRespID(respID string) string {
	s := strings.TrimPrefix(respID, "resp_")
	if len(s) > 8 {
		s = s[len(s)-8:]
	}
	if s == "" {
		s = "00000000"
	}
	return s
}
