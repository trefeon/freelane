// Ported from backend/internal/server/relay_omp_audit_test.go (M0 slice 6).

package gateway

// Streaming relay regressions: ID/index assembly across the streaming
// relays. Every test drives the relay code directly with scripted upstream
// SSE or chunk maps — no network, no timing, deterministic.
//
// M0 slice 6: TestResponsesStreamSynthesizesMissingCallID stays out (it
// needs relayResponsesStream, which lands with the Responses slice) and
// auditMapper is dropped with it — it needs the deferred tool mapper, so
// the capture test below drives the rewriter without a toolMap.

import (
	"testing"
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

// TestCaptureDeltaKeysSyntheticIndex pins int-aware stream identity capture:
// per-index accumulation must key the synthetic fragment under its own index.
// Before the fix both fragments merged under key 0, concatenating unrelated
// argument bytes into one canonical key and dropping the second id.
func TestCaptureDeltaKeysSyntheticIndex(t *testing.T) {
	rw := newChunkRewriter(&relayStats{})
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
