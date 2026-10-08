package server

// Shared stream-relay plumbing (issues #245/#246/#247/#248/#276): the XML
// tool-call feed/flush core used by all three relays, the end_turn
// pipeline, the common prologue/keepalive helpers and the shared
// non-streaming drain loop. Protocol-specific framing stays in each relay
// (openai_stream.go / anthropic_stream.go / responses_stream.go).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/convert"
	"freebuff-proxy/backend/internal/phasetiming"
	"freebuff-proxy/backend/internal/reasoningcache"
	"io"
	"net/http"
	"sort"
	"time"
)

// --- XML tool-call extraction: feed (map-level) ---

// feedXMLToolCalls feeds one unmarshalled chat chunk through the stream's
// XML tool-call extractor and rewrites it in place: withheld block text is
// removed from delta.content (the key is dropped when empty) and completed
// calls are appended as native tool_calls fragments with per-stream
// sequential indexes so they cannot collide with upstream indexes. Existing
// native tool_calls fragments are left untouched. Returns whether the chunk
// map was mutated (the caller decides whether to re-marshal) and whether
// any extracted fragment was appended (the OpenAI relay's xmlCallsSeen
// signal feeds its terminal finish_reason flip).
func feedXMLToolCalls(xmlExtractor *convert.XMLToolCallExtractor, chunk map[string]any, xmlCallIndex *int) (mutated, appended bool) {
	changed := false
	rawChoices, _ := chunk["choices"].([]any)
	for _, raw := range rawChoices {
		choice, _ := raw.(map[string]any)
		if choice == nil {
			continue
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta == nil {
			continue
		}
		content, _ := delta["content"].(string)
		if content == "" {
			continue
		}
		tcs, _ := delta["tool_calls"].([]any)
		text, merged, textChanged, grew := convert.FeedXMLContent(xmlExtractor, xmlCallIndex, tcs, content)
		if textChanged {
			if text == "" {
				delete(delta, "content")
			} else {
				delta["content"] = text
			}
			changed = true
		}
		if grew {
			delta["tool_calls"] = merged
			appended = true
		}
	}
	return changed, appended
}

// drainXMLToolCalls releases any still-open XML candidate block at stream
// end. It returns the trailing scrubbed text and the completed calls as
// native tool_calls fragments (end_turn stripped, sequential synthetic
// indexes continuing the stream's counter). No-op result (empty text, no
// fragments) when nothing was buffered. Callers frame the protocol chunk
// themselves (each relay accumulates through its own path).
func drainXMLToolCalls(xmlExtractor *convert.XMLToolCallExtractor, xmlCallIndex *int) (string, []any) {
	ft, fc := xmlExtractor.Flush()
	if ft == "" && len(fc) == 0 {
		return "", nil
	}
	frags := make([]any, 0, len(fc))
	for _, call := range fc {
		if call.Function.Name == "end_turn" || call.Function.Name == "decide" {
			continue // strip-parity: never relay the proxy-injected pseudo-tool
		}
		frags = append(frags, convert.ToolCallDeltaFragment(*xmlCallIndex, call))
		*xmlCallIndex++
	}
	return ft, frags
}

// --- Anthropic XML tool-call wrappers (issue #151; folded from
// streamxml_anthropic.go / streamxml_openai.go, which held only these
// shims plus the shared-core pointer) ---

// feedAnthropicXMLToolCalls feeds one upstream content delta through the
// stream's XML tool-call extractor and rewrites the delta in place: withheld
// block text is removed from content (the key is dropped when empty) and any
// completed calls are appended as native tool-call fragments with per-stream
// sequential indexes so they cannot collide with upstream indexes. Existing
// native tool_calls fragments are left untouched. The delta is only rewritten
// when the extractor actually withheld or consumed text (shared core, issue
// #245).
func feedAnthropicXMLToolCalls(xmlExtractor *convert.XMLToolCallExtractor, chunk map[string]any, xmlCallIndex *int) {
	feedXMLToolCalls(xmlExtractor, chunk, xmlCallIndex)
}

// flushAnthropicXMLToolCalls releases any still-open XML candidate block at
// stream end through the same accumulation path (trailing text and/or native
// tool-call fragments continuing the stream's sequential indexes) so text
// and tool_use blocks emit normally before finalize. No-op when nothing was
// buffered.
func (s *Server) flushAnthropicXMLToolCalls(send func(map[string]any), sendStruct func(string, any), st *anthropicStreamState, xmlExtractor *convert.XMLToolCallExtractor, xmlCallIndex *int) {
	ft, frags := drainXMLToolCalls(xmlExtractor, xmlCallIndex)
	if ft == "" && len(frags) == 0 {
		return
	}
	delta := make(map[string]any)
	if ft != "" {
		delta["content"] = ft
	}
	if len(frags) > 0 {
		delta["tool_calls"] = frags
	}
	s.accumulateAnthropicChunk(send, sendStruct, st, map[string]any{
		"id":      "chatcmpl-flush",
		"object":  "chat.completion.chunk",
		"created": time.Now().Unix(),
		"model":   st.model,
		"choices": []any{map[string]any{"delta": delta}},
	})
}

// --- end_turn pseudo-tool pipeline (map-level) ---

// trackToolCallIndexesInChunk records per-stream tool-call state on an
// unmarshalled chunk BEFORE StripEndTurnToolCalls deletes the end_turn
// entries: end_turn indexes feed the downstream continuation-fragment drop
// (later argument fragments carry the same index but an empty name), and
// any real named call flips seenRealToolCalls so the terminal finish_reason
// rewrite never downgrades a genuine tool-call turn to stop. seenReal may
// be nil (the Responses relay gates on found instead).
func trackToolCallIndexesInChunk(chunk map[string]any, endTurnCallIndexes map[int]bool, seenRealToolCalls *bool, foundEndTurn *bool) {
	choices, _ := chunk["choices"].([]any)
	for _, raw := range choices {
		choice, _ := raw.(map[string]any)
		if choice == nil {
			continue
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta == nil {
			continue
		}
		tcs, _ := delta["tool_calls"].([]any)
		for _, tc := range tcs {
			tcMap, _ := tc.(map[string]any)
			if tcMap == nil {
				continue
			}
			fn, _ := tcMap["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if name == "end_turn" || name == "decide" {
				if i, ok := tcMap["index"].(float64); ok {
					endTurnCallIndexes[int(i)] = true
					if foundEndTurn != nil {
						*foundEndTurn = true
					}
				}
			} else if name != "" && seenRealToolCalls != nil {
				*seenRealToolCalls = true
			}
		}
	}
}

// processEndTurnCalls runs the end_turn pipeline on an unmarshalled chunk:
// track indexes before stripping, strip the pseudo-tool, drop continuation
// fragments for the stripped indexes. found reports whether an end_turn
// call was present; toolCallsRemaining mirrors StripEndTurnToolCalls after
// the continuation drop; emptied reports whether a choice's tool_calls list
// was emptied by the drop; mutated reports whether the chunk map was
// rewritten (strip or drop) so callers know to re-marshal. Both relays
// orbit this core so end_turn semantics change in one place (issue #246).
func processEndTurnCalls(chunk map[string]any, endTurnCallIndexes map[int]bool, seenRealToolCalls *bool, stripAlways bool) (found, toolCallsRemaining, emptied, mutated bool) {
	trackToolCallIndexesInChunk(chunk, endTurnCallIndexes, seenRealToolCalls, &found)
	// The Responses relay strips on every chunk (historical behavior — its
	// own foundEndTurn gate controls the extra flips); the OpenAI relay
	// only strips chunks that actually carried an end_turn (historically
	// gated on the "end_turn" substring), because StripEndTurnToolCalls
	// flips a tool_calls terminal to stop and a real-call stream must keep
	// its finish_reason. Apply the strip conditionally to preserve both.
	remaining := true
	if stripAlways || found {
		remaining, _ = convert.StripEndTurnToolCalls(chunk)
		mutated = true
	}
	dropped, emptied := dropEndTurnContinuationsInChunk(chunk, endTurnCallIndexes)
	if emptied {
		remaining = false
	}
	if dropped {
		mutated = true
	}
	return found, remaining, emptied, mutated
}

// --- shared stream-relay prologue (issue #247) ---

// newStreamRelay performs the prologue every streaming relay shares: SSE
// headers, the flusher check, WriteHeader(200), the ": connecting" grace
// flush, the keepalive ticker, the upstream line channel with its read
// loop, and the client-write clock. Only the keepalive frame text differs
// per protocol (maybeKeepalive carries it). ok is false when the response
// writer cannot flush; callers log the warning and return.
func newStreamRelay(ctx context.Context, w http.ResponseWriter, r io.Reader) (flusher http.Flusher, keepalive *time.Ticker, lines <-chan lineChunk, lastWrite *time.Time, ok bool) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Content-Type-Options", "nosniff")
	flusher, ok = w.(http.Flusher)
	if !ok {
		return nil, nil, nil, nil, false
	}
	w.WriteHeader(http.StatusOK)

	// The official CLI client treats a ": connecting" comment as the signal
	// that headers have flushed and the stream is live (grace flush): write
	// it before relaying anything so a client-side timeout can never fire
	// during a long upstream admission pause. Comment frames are ignored by
	// SSE parsers.
	_, _ = io.WriteString(w, ": connecting\n\n")
	flusher.Flush()

	keepalive = time.NewTicker(keepaliveInterval)
	// Buffered channel decouples upstream read-ahead from downstream
	// Write+Flush syscall latency: the scanner can keep filling while the
	// client socket drains, so a slow WAN client never stalls the upstream
	// producer and upstream burst never stalls on a single Flush. 64 is
	// enough for a full streaming window without blocking (freebuff bursts
	// ~70-120 deltas/s).
	ch := make(chan lineChunk, 64)
	go relayReadLoop(ctx, r, ch)
	now := time.Now()
	return flusher, keepalive, ch, &now, true
}

// streamErrorAttrs builds the structured attributes for a mid-stream death
// (upstream read failure after WriteHeader(200)): the downstream access
// line keeps status 200, so without req_id + relay progress (chunks/bytes/
// elapsed) the failure is uncorrelated noise. req_id rides the request
// context (chatCore stamps it); relays driven directly in tests carry none
// and omit the key.
func streamErrorAttrs(ctx context.Context, chatStart time.Time, stats *relayStats, err error) []any {
	attrs := []any{
		"err", err,
		"elapsed_ms", time.Since(chatStart).Milliseconds(),
		"chunks", stats.chunks,
		"bytes", stats.bytes,
	}
	if reqID := reqIDFrom(ctx); reqID != "" {
		attrs = append(attrs, "req_id", reqID)
	}
	return attrs
}

// maybeKeepalive writes the protocol's keepalive frame when the relay has
// been silent past keepaliveInterval, advancing the client-write clock. The
// three relays select on the same ticker; the frame text is the only
// difference ("event: ping" carries the SSE event name for the Anthropic /
// Responses surfaces, plain comments elsewhere). Returns true when written.
func maybeKeepalive(w http.ResponseWriter, flusher http.Flusher, lastWrite *time.Time, frame string) bool {
	if time.Since(*lastWrite) < keepaliveInterval {
		return false
	}
	_, _ = io.WriteString(w, frame)
	*lastWrite = time.Now()
	flusher.Flush()
	return true
}

// flushCoalesced flushes the client stream unless more upstream lines are
// already queued: during a token burst the loop drains every pending line
// into the socket buffer first and pays one Flush per batch instead of one
// per chunk. When the queue is empty (interactive single-token pacing) it
// flushes immediately, so per-token latency never waits for a batch. The
// relay loop outpaces upstream arrival by ~1000x (µs vs ms), so the queue
// is empty on almost every chunk and the only skipped flushes are the ones
// a burst made redundant — starvation is impossible in practice, and every
// terminal path flushes explicitly.
func flushCoalesced(flusher http.Flusher, lines <-chan lineChunk) {
	if len(lines) == 0 {
		flusher.Flush()
	}
}

// --- struct-encoded SSE events (Phase 4) ---
//
// The hottest per-chunk events (text/thinking/argument deltas) used to
// marshal map[string]any literals (~10 allocs each). These structs marshal
// byte-identical output (encoding/json sorts map keys; fields are declared
// in sorted order) for ~2 allocs. Rare events (block starts/stops,
// terminal frames) keep maps — clarity over micro-savings there.

// sendEvent writes one SSE event frame (event line + data payload) without
// flushing: the per-chunk tail flushes once, coalesced across the events
// one chunk emits. ev is a struct on hot paths, a map elsewhere.
func sendEvent(w http.ResponseWriter, event string, ev any) {
	b, _ := json.Marshal(ev)
	_, _ = io.WriteString(w, "event: ")
	_, _ = io.WriteString(w, event)
	_, _ = io.WriteString(w, "\n")
	_, _ = convert.WriteSSE(w, b)
}

// anthropicDeltaEvent is the sorted-key envelope for Anthropic
// content_block_delta events.
type anthropicDeltaEvent[D any] struct {
	Delta D      `json:"delta"`
	Index int    `json:"index"`
	Type  string `json:"type"`
}

// anthropicTextDelta is a text_delta payload.
type anthropicTextDelta struct {
	Text string `json:"text"`
	Type string `json:"type"`
}

// anthropicThinkingDelta is a thinking_delta payload.
type anthropicThinkingDelta struct {
	Thinking string `json:"thinking"`
	Type     string `json:"type"`
}

// anthropicInputJSONDelta is an input_json_delta payload.
type anthropicInputJSONDelta struct {
	PartialJSON string `json:"partial_json"`
	Type        string `json:"type"`
}

// responsesTextDeltaEvent is a response.output_text.delta event.
type responsesTextDeltaEvent struct {
	ContentIndex int    `json:"content_index"`
	Delta        string `json:"delta"`
	ItemID       string `json:"item_id"`
	OutputIndex  int    `json:"output_index"`
	Type         string `json:"type"`
}

// responsesArgsDeltaEvent is a response function-arguments delta event
// (both the function_call_arguments and custom_tool_call_input names share
// the payload shape; only the event line differs).
type responsesArgsDeltaEvent struct {
	Delta       string `json:"delta"`
	ItemID      string `json:"item_id"`
	OutputIndex int    `json:"output_index"`
	Type        string `json:"type"`
}

// errDrainUpstreamDecode marks an accumulator decode failure inside
// drainUpstream; relays build their own protocol envelope from it.
var errDrainUpstreamDecode = errors.New("upstream decode")

// errDrainUpstreamScan marks a scanner/stream error inside drainUpstream.
var errDrainUpstreamScan = errors.New("upstream stream")

// drainUpstream drains one upstream SSE stream into acc: scanner setup with
// the shared maxStreamLine buffer, the TTFB phase timing on the first line,
// acc.Add's per-chunk error surface, and the scanner.Err + ctx.Err guards.
// onLine, when given, runs on every raw line BEFORE it is fed to the
// accumulator (used by the OpenAI relay's native-tool-call probe). The
// caller only shapes the error response after a non-nil return.
func drainUpstream(ctx context.Context, r io.Reader, acc *convert.Accumulator, stats *relayStats, chatStart time.Time, onLine ...func([]byte)) error {
	scanner := bufio.NewScanner(r)
	raw := scannerBufPool.Get().(*[]byte)
	defer scannerBufPool.Put(raw)
	scanner.Buffer(*raw, maxStreamLine)
	first := true
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			// relay marks the turn aborted instead of shaping the
			// truncated prefix as a complete stop/tool_calls turn.
			return err
		}
		if first {
			first = false
			phasetiming.FromContext(ctx).Since(phasetiming.UpstreamTTFBMS, chatStart)
		}
		line := scanner.Bytes()
		for _, hook := range onLine {
			hook(line)
		}
		if err := acc.Add(line); err != nil {
			return fmt.Errorf("%w: %v", errDrainUpstreamDecode, err)
		}
		stats.chunks++
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() == nil {
			return fmt.Errorf("%w: %v", errDrainUpstreamScan, err)
		}
		return ctx.Err()
	}
	return nil
}

// --- canonical tool-call key builder (issue #276) ---

// buildCanonicalToolKey reduces per-index accumulated tool calls to the
// canonical identity key in upstream index order (the order the relayed
// fragments reconstruct the client's tool_calls array from). Calls whose id
// never arrived are skipped, matching the toolIDs list put alongside the
// key. extract returns the (id, name, args) triple for one accumulator
// entry; sanitize, when given, rewrites the id before keying (Anthropic
// relays sanitize upstream ids before emitting, so the key must match what
// clients echo).
func buildCanonicalToolKey[T any](calls map[int]T, extract func(T) (id, name, args string)) string {
	indexes := make([]int, 0, len(calls))
	for i := range calls {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	triples := make([][3]string, 0, len(indexes))
	for _, i := range indexes {
		id, name, args := extract(calls[i])
		if id == "" {
			continue
		}
		triples = append(triples, [3]string{id, name, args})
	}
	return reasoningcache.CanonicalToolKey(triples)
}
