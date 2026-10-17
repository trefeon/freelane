// Ported from backend/internal/server/relay_xml_test.go (M0 slice 7).
// Ported from backend/internal/server/relay_unclosed_xml_test.go (M0 slice 7).

package gateway

// Non-streaming finalize tests for the drained path: relayJSON must mirror
// the streaming relay's finish_reason handling for native and XML-extracted
// tool calls — an end_turn-named call rides through untouched, an extracted
// XML call flips an upstream "stop" to "tool_calls", and the native guard
// keeps an upstream "stop" when native fragments were seen. The guard case
// is a streaming test (the legacy comment calls it a "relayJSON guard
// mirror", but its body drives s.relayStream) and is ported onto
// relayStream as-is.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestRelayJSONEndTurnNameRidesThrough pins non-streaming parity with the
// streaming relay: a call named end_turn is ordinary payload — it stays in
// message.tool_calls and finish_reason stays "tool_calls" (no name-based
// filtering on the drained path either).
func TestRelayJSONEndTurnNameRidesThrough(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()

	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-nj","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_et","type":"function","function":{"name":"end_turn","arguments":"{}"}}]},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-nj","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
		testutilSSE(`{"id":"chatcmpl-nj","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`),
	}, "")

	s.relayJSON(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now())

	var out struct {
		Choices []struct {
			Message struct {
				ToolCalls []any `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, truncateStr(rec.Body.String(), 400))
	}
	if len(out.Choices) != 1 {
		t.Fatalf("choices = %d, want 1", len(out.Choices))
	}
	if len(out.Choices[0].Message.ToolCalls) != 1 {
		t.Errorf("tool_calls = %d, want 1 (name rides through)", len(out.Choices[0].Message.ToolCalls))
	}
	if out.Choices[0].FinishReason != "tool_calls" {
		t.Errorf("finish_reason = %q, want tool_calls", out.Choices[0].FinishReason)
	}
}

// TestRelayJSONXMLExtractedCallFinishFlip pins non-streaming finish_reason
// parity for extracted XML calls: the accumulator extracts the call into
// message.tool_calls with upstream finish "stop", and the relay must flip it
// to "tool_calls" so clients see a complete tool-call turn (mirroring the
// streaming XML flip).
func TestRelayJSONXMLExtractedCallFinishFlip(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()

	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-nx","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"<tool_call><function=bash><parameter=command>pwd</parameter></function></tool_call>"},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-nx","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
		testutilSSE(`{"id":"chatcmpl-nx","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`),
	}, "")

	s.relayJSON(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now())

	var out struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, truncateStr(rec.Body.String(), 400))
	}
	if len(out.Choices) != 1 {
		t.Fatalf("choices = %d, want 1", len(out.Choices))
	}
	tcs := out.Choices[0].Message.ToolCalls
	if len(tcs) != 1 || tcs[0].Function.Name != "bash" {
		t.Errorf("tool_calls = %+v, want one extracted bash call", tcs)
	}
	if out.Choices[0].FinishReason != "tool_calls" {
		t.Errorf("finish_reason = %q, want tool_calls (extracted call)", out.Choices[0].FinishReason)
	}
}

// TestRelayReviewFixUnclosedXMLNativeGuard pins the native guard on the
// relay the body actually drives (the legacy comment calls it the "relayJSON
// guard mirror", but it calls s.relayStream): when native tool-call
// fragments were seen, a terminal "stop" is deliberate and no synthetic
// tool_calls finish is appended even though the flush also releases an
// extracted call.
func TestRelayReviewFixUnclosedXMLNativeGuard(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()

	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-rn","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_n","type":"function","function":{"name":"search","arguments":"{}"}}]},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-rn","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"<tool_call>` + "```json\\n{\\\"name\\\":\\\"bash\\\",\\\"arguments\\\":{\\\"command\\\":\\\"pwd\\\"}}\\n```" + `"},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-rn","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
	}, "")

	s.relayStream(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now())
	body := rec.Body.String()

	if !strings.Contains(body, `"name":"search"`) || !strings.Contains(body, `"name":"bash"`) {
		t.Errorf("both native and extracted calls must be relayed: %q", truncateStr(body, 600))
	}
	if strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Errorf("native delivery keeps the upstream stop: %q", truncateStr(body, 600))
	}
	if !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Errorf("terminal stop missing: %q", truncateStr(body, 600))
	}
}
