package server

// Slice-B audit regressions: ID/index assembly across the streaming relays.
//
// Every test drives the relay code directly with scripted upstream SSE or
// chunk maps — no network, no timing, deterministic. Coordinator commands:
//
//	go test ./backend/internal/server/ -run 'TestReshapeBufferSeparatesXMLSyntheticIndex|TestStripTextFallbackKeepsSyntheticIndex|TestCaptureDeltaKeysSyntheticIndex|TestRelayStreamCleanEOFTruncatedReshapeErrors|TestRelayStreamCleanEOFSuppressedRendersText|TestResponsesStreamErrorPrunesUnresolvedWithheld|TestResponsesStreamSynthesizesMissingCallID' -count=1 -v
//
// The first six fail on the pre-audit tree (red run); the last documents the
// Responses non-stream parity gap fixed alongside.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// auditToolFrag renders one upstream delta.tool_calls fragment. index keeps
// its Go type on purpose: float64 simulates JSON-decoded wire entries, int
// simulates proxy-authored synthetics (convert.ToolCallDeltaFragment as the
// stage-3 XML feed appends them).
func auditToolFrag(index any, id, wire, args string) map[string]any {
	fn := map[string]any{}
	if wire != "" {
		fn["name"] = wire
	}
	if args != "" {
		fn["arguments"] = args
	}
	return map[string]any{"index": index, "id": id, "function": fn}
}

// auditChunkSSE marshals one chat chunk map into a single SSE data frame.
func auditChunkSSE(t *testing.T, id string, tcs []any, finish *string) string {
	t.Helper()
	delta := map[string]any{}
	if len(tcs) > 0 {
		delta["tool_calls"] = tcs
	}
	choice := map[string]any{"index": 0, "delta": delta}
	if finish != nil {
		choice["finish_reason"] = *finish
	} else {
		choice["finish_reason"] = nil
	}
	chunk := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": 1,
		"model":   "m",
		"choices": []any{choice},
	}
	b, err := json.Marshal(chunk)
	if err != nil {
		t.Fatalf("marshal chunk: %v", err)
	}
	return testutilSSE(string(b))
}

// auditDeltaChunk builds the decoded chunk map for direct pipeline calls.
func auditDeltaChunk(tcs ...any) map[string]any {
	return map[string]any{
		"id":      "chatcmpl-audit",
		"object":  "chat.completion.chunk",
		"created": 1,
		"model":   "m",
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         map[string]any{"tool_calls": []any(tcs)},
			"finish_reason": nil,
		}},
	}
}

// TestReshapeBufferSeparatesXMLSyntheticIndex pins int-aware reshape
// buffering: a native ruled call at wire index 0 and an XML-extracted ruled
// call at synthetic int index 1 must buffer separately. Before the fix the
// float64-only assertion miskeyed the synthetic as index 0, merging both
// argument strings; the flush then re-split the glued bytes and stamped the
// second call with a synthesized fan-out id, discarding the upstream id.
func TestReshapeBufferSeparatesXMLSyntheticIndex(t *testing.T) {
	rw := newChunkRewriter(&relayStats{toolMap: splitStreamMapper(t)})
	rw.reshapeBuffer(auditDeltaChunk(
		auditToolFrag(float64(0), "call_0", "read_files", `{"paths":["a.go"]}`),
	))
	rw.reshapeBuffer(auditDeltaChunk(
		auditToolFrag(1, "xcall_1", "read_files", `{"paths":["b.go"]}`),
	))
	if len(rw.reshapeBuf) != 2 {
		t.Fatalf("buffered indexes = %d, want 2 (0 and synthetic 1)", len(rw.reshapeBuf))
	}
	if rw.reshapeMaxIdx != 1 {
		t.Errorf("reshapeMaxIdx = %d, want 1 (synthetic index must count)", rw.reshapeMaxIdx)
	}
	chunk := splitTerminalChunk()
	if !rw.reshapeFlush(chunk) {
		t.Fatal("reshapeFlush injected nothing")
	}
	tcs := splitFlushedCalls(t, chunk)
	if len(tcs) != 2 {
		t.Fatalf("injected calls = %d, want 2", len(tcs))
	}
	byArgs := map[string]map[string]any{}
	for _, raw := range tcs {
		tc := raw.(map[string]any)
		fn := tc["function"].(map[string]any)
		byArgs[fn["arguments"].(string)] = tc
	}
	second, ok := byArgs[`{"path":"b.go"}`]
	if !ok {
		t.Fatalf("no reshaped call for b.go in %v", byArgs)
	}
	if second["id"] != "xcall_1" {
		t.Errorf("b.go call id = %v, want xcall_1 (upstream id must survive)", second["id"])
	}
	if second["index"] != 1 {
		t.Errorf("b.go call index = %v, want 1", second["index"])
	}
}

// TestStripTextFallbackKeepsSyntheticIndex pins int-aware fallback stripping:
// an XML-extracted unroutable call at synthetic int index 3 must record its
// own index. Before the fix it misrecorded index 0, so the NEXT chunk's
// nameless continuation of the real index-0 call resolved to the unroutable
// wire and was stripped — silently deleting the real call's arguments.
func TestStripTextFallbackKeepsSyntheticIndex(t *testing.T) {
	rw := newChunkRewriter(&relayStats{toolMap: splitStreamMapper(t)})
	first := auditDeltaChunk(
		auditToolFrag(float64(0), "call_0", "get_weather", ""),
		auditToolFrag(3, "xcall_3", "suggest_followups", `{"followups":[]}`),
	)
	if !rw.stripTextFallbackCalls(first) {
		t.Fatal("strip recorded nothing for the synthetic fallback call")
	}
	if _, ok := rw.textFallbackWires[3]; !ok {
		t.Error("synthetic fallback wire not recorded under index 3")
	}
	if _, ok := rw.textFallbackWires[0]; ok {
		t.Error("synthetic fallback wire misattributed to index 0")
	}
	second := auditDeltaChunk(
		auditToolFrag(float64(0), "", "", `{"city":"SF"}`),
	)
	rw.stripTextFallbackCalls(second)
	kept, _ := second["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)["tool_calls"].([]any)
	if len(kept) != 1 {
		t.Fatalf("real index-0 continuation stripped, want it relayed (kept=%d)", len(kept))
	}
}

// TestCaptureDeltaKeysSyntheticIndex pins int-aware stream identity capture:
// per-index accumulation must key the synthetic fragment under its own index.
// Before the fix both fragments merged under key 0, concatenating unrelated
// argument bytes into one canonical key and dropping the second id.
func TestCaptureDeltaKeysSyntheticIndex(t *testing.T) {
	rw := newChunkRewriter(&relayStats{toolMap: splitStreamMapper(t)})
	rw.captureDelta(auditDeltaChunk(
		auditToolFrag(float64(0), "call_0", "read", `{"path":"a.go"}`),
		auditToolFrag(1, "xcall_1", "read", `{"path":"b.go"}`),
	))
	if len(rw.streamToolCalls) != 2 {
		t.Fatalf("streamToolCalls keys = %d, want 2", len(rw.streamToolCalls))
	}
	if rw.streamToolCalls[1] == nil || rw.streamToolCalls[1].id != "xcall_1" {
		t.Error("synthetic fragment identity lost (want xcall_1 under key 1)")
	}
}

// TestRelayStreamCleanEOFTruncatedReshapeErrors pins the honest failure: a
// stream that closes without a finish_reason while a ruled buffer holds
// truncated bytes must surface a transport-style error, never a tool_calls
// success carrying malformed arguments.
func TestRelayStreamCleanEOFTruncatedReshapeErrors(t *testing.T) {
	s := testRelayServer()
	ss := auditChunkSSE(t, "chatcmpl-te", []any{
		auditToolFrag(float64(0), "call_1", "read_files", `{"paths":["a.go`),
	}, nil)
	rec := httptest.NewRecorder()
	s.relayStream(context.Background(), rec, strings.NewReader(ss), &relayStats{toolMap: splitStreamMapper(t)}, time.Now())
	body := rec.Body.String()
	if !strings.Contains(body, "truncated tool arguments") {
		t.Errorf("body missing truncation error: %q", truncateStr(body, 500))
	}
	if strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Error("truncated turn presented as tool_calls success, want an error frame")
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Error("body missing [DONE] terminator")
	}
}

// TestRelayStreamCleanEOFSuppressedRendersText pins the stranded-text
// recovery: a ruled buffer the flush classifies as unroutable (OMP
// empty-gravity) must still render its terminal text when the stream ends
// without a finish_reason chunk.
func TestRelayStreamCleanEOFSuppressedRendersText(t *testing.T) {
	s := testRelayServer()
	ss := auditChunkSSE(t, "chatcmpl-tx", []any{
		auditToolFrag(float64(0), "call_g", "gravity_index", `{}`),
	}, nil)
	rec := httptest.NewRecorder()
	s.relayStream(context.Background(), rec, strings.NewReader(ss), &relayStats{toolMap: splitStreamMapper(t)}, time.Now())
	body := rec.Body.String()
	if !strings.Contains(body, "Gravity Index") {
		t.Errorf("body missing suppressed fallback text: %q", truncateStr(body, 500))
	}
	if !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Error("text turn missing finish_reason stop")
	}
}

// auditSSEThenErrReader yields scripted SSE lines, then a transport-style
// error (the errAfterLineReader pattern with caller-supplied content).
type auditSSEThenErrReader struct {
	lines []string
	err   error
}

func (r *auditSSEThenErrReader) Read(p []byte) (int, error) {
	if len(r.lines) > 0 {
		line := r.lines[0]
		r.lines = r.lines[1:]
		return copy(p, line), nil
	}
	return 0, r.err
}

// TestResponsesStreamErrorPrunesUnresolvedWithheld pins failed-output honesty:
// a withheld family call that never resolved must not appear in the
// response.failed output with an empty name and partial args — it was never
// announced, so claiming it rewrites what the client saw.
func TestResponsesStreamErrorPrunesUnresolvedWithheld(t *testing.T) {
	s := testRelayServer()
	line := auditChunkSSE(t, "chatcmpl-pe", []any{
		auditToolFrag(float64(0), "call_1", "read_files", `{"paths":["a`),
	}, nil)
	rec := httptest.NewRecorder()
	r := &auditSSEThenErrReader{lines: []string{line}, err: errors.New("connection reset by peer")}
	s.relayResponsesStream(context.Background(), rec, r, &relayStats{toolMap: splitStreamMapper(t)}, time.Now(), "m", "resp_prune")
	var failed map[string]any
	for _, ev := range collectSSEFrames(t, rec.Body.String()) {
		if ev.event == "response.failed" {
			failed = ev.data
		}
	}
	if failed == nil {
		t.Fatalf("stream missing response.failed: %q", truncateStr(rec.Body.String(), 500))
	}
	resp, _ := failed["response"].(map[string]any)
	out, _ := resp["output"].([]any)
	for _, raw := range out {
		if item, _ := raw.(map[string]any); item["type"] == "function_call" {
			t.Errorf("failed output claims undelivered function_call item: %v", item)
		}
	}
}

// TestResponsesStreamSynthesizesMissingCallID pins stream/non-stream parity:
// the non-streaming leg synthesizes call_<rand> when the upstream never sent
// an id; the stream must give every function_call the same stable non-empty
// identity instead of emitting empty call_ids two parallel calls would share.
func TestResponsesStreamSynthesizesMissingCallID(t *testing.T) {
	s := testRelayServer()
	finish := "tool_calls"
	ss := auditChunkSSE(t, "chatcmpl-si", []any{
		auditToolFrag(float64(0), "", "get_weather", `{"city":"SF"}`),
		auditToolFrag(float64(1), "", "get_weather", `{"city":"LA"}`),
	}, &finish)
	rec := httptest.NewRecorder()
	s.relayResponsesStream(context.Background(), rec, strings.NewReader(ss), &relayStats{toolMap: splitStreamMapper(t)}, time.Now(), "m", "resp_syn")
	seen := map[string]string{}
	for _, ev := range collectSSEFrames(t, rec.Body.String()) {
		if ev.event != "response.function_call_arguments.done" {
			continue
		}
		callID, _ := ev.data["call_id"].(string)
		if callID == "" {
			t.Error("function_call done event carries empty call_id")
			continue
		}
		args, _ := ev.data["arguments"].(string)
		if prev, dup := seen[args]; dup && prev != callID {
			t.Errorf("same args carry diverging call_ids %q vs %q", prev, callID)
		}
		seen[args] = callID
	}
	if len(seen) != 2 {
		t.Fatalf("done events with call_ids = %d, want 2", len(seen))
	}
	ids := map[string]bool{}
	for _, id := range seen {
		ids[id] = true
	}
	if len(ids) != 2 {
		t.Error("parallel calls share one call_id, want distinct identities")
	}
}

// TestResponsesStreamExtractedCallSurvivesStrippedIndex guards the
// load-bearing float64-only match in dropEndTurnContinuationsInChunk: the
// Responses relay feeds XML extraction BEFORE the end_turn drop, so a freshly
// extracted call whose synthetic index equals an already-stripped end_turn
// index must survive. An int-aware drop would delete it and lose the call.
func TestResponsesStreamExtractedCallSurvivesStrippedIndex(t *testing.T) {
	s := testRelayServer()
	finish := "tool_calls"
	var sb strings.Builder
	sb.WriteString(auditChunkSSE(t, "chatcmpl-g1", []any{
		auditToolFrag(float64(0), "call_0", "get_weather", ""),
		auditToolFrag(float64(1), "call_e", "end_turn", "{}"),
	}, nil))
	contentChunk := map[string]any{
		"id":      "chatcmpl-g1",
		"object":  "chat.completion.chunk",
		"created": 1,
		"model":   "m",
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{
				"content": `<tool_call>{"name":"get_weather","arguments":{"city":"LA"}}</tool_call>`,
				"tool_calls": []any{
					auditToolFrag(float64(0), "", "", `{"city":"SF"}`),
				},
			},
			"finish_reason": nil,
		}},
	}
	b, err := json.Marshal(contentChunk)
	if err != nil {
		t.Fatalf("marshal content chunk: %v", err)
	}
	sb.WriteString(testutilSSE(string(b)))
	sb.WriteString(auditChunkSSE(t, "chatcmpl-g1", nil, &finish))
	rec := httptest.NewRecorder()
	s.relayResponsesStream(context.Background(), rec, strings.NewReader(sb.String()), &relayStats{toolMap: splitStreamMapper(t)}, time.Now(), "m", "resp_guard")
	var completed map[string]any
	for _, ev := range collectSSEFrames(t, rec.Body.String()) {
		if ev.event == "response.completed" {
			completed = ev.data
		}
		if ev.event == "response.failed" {
			t.Fatalf("stream failed, want completed: %q", truncateStr(rec.Body.String(), 500))
		}
	}
	if completed == nil {
		t.Fatalf("stream missing response.completed: %q", truncateStr(rec.Body.String(), 500))
	}
	resp, _ := completed["response"].(map[string]any)
	out, _ := resp["output"].([]any)
	calls := 0
	for _, raw := range out {
		if item, _ := raw.(map[string]any); item["type"] == "function_call" {
			calls++
			if item["name"] == "end_turn" {
				t.Error("end_turn pseudo-tool leaked to the client")
			}
		}
	}
	if calls != 2 {
		t.Errorf("function_call items = %d, want 2 (live SF call + extracted LA call)", calls)
	}
}
