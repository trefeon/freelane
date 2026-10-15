package server

// Streaming relay regressions: ID/index assembly across the streaming
// relays. Every test drives the relay code directly with scripted upstream
// SSE or chunk maps — no network, no timing, deterministic.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"freelane/backend/internal/convert"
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

// auditMapper normalizes a request whose single tool name is wire-legal:
// the mapper restores it by identity, and the relays consult it for the
// restore pass.
func auditMapper(t *testing.T) convert.ToolMapper {
	t.Helper()
	_, mapper, err := convert.NormalizeRequestMapped([]byte(
		`{"model":"m","messages":[{"role":"user","content":"hi"}],`+
			`"tools":[{"type":"function","function":{"name":"get_weather","description":"w","parameters":{"type":"object"}}}]}`), "")
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	return mapper
}

// TestCaptureDeltaKeysSyntheticIndex pins int-aware stream identity capture:
// per-index accumulation must key the synthetic fragment under its own index.
// Before the fix both fragments merged under key 0, concatenating unrelated
// argument bytes into one canonical key and dropping the second id.
func TestCaptureDeltaKeysSyntheticIndex(t *testing.T) {
	rw := newChunkRewriter(&relayStats{toolMap: auditMapper(t)})
	rw.captureDelta(auditDeltaChunk(
		auditToolFrag(float64(0), "call_0", "get_weather", `{"city":"SF"}`),
		auditToolFrag(1, "xcall_1", "get_weather", `{"city":"LA"}`),
	))
	if len(rw.streamToolCalls) != 2 {
		t.Fatalf("streamToolCalls keys = %d, want 2", len(rw.streamToolCalls))
	}
	if rw.streamToolCalls[1] == nil || rw.streamToolCalls[1].id != "xcall_1" {
		t.Error("synthetic fragment identity lost (want xcall_1 under key 1)")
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
	s.relayResponsesStream(context.Background(), rec, strings.NewReader(ss), &relayStats{toolMap: auditMapper(t)}, time.Now(), "m", "resp_syn")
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
