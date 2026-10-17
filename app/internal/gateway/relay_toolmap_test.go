// Ported from backend/internal/server/relay_protocol_fixes_test.go (M0 slice 9).

package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"freelane/app/internal/convert"
)

// TestOpenAIStreamXMLFlushRestoresClientToolNames pins the flush-only path:
// a tool call extracted from an UNCLOSED XML block at stream end is relayed
// as a synthetic native chunk that must run the same client tool-name
// restore as the normal chunk path (the model echoes the legalized wire
// name it was shown).
func TestOpenAIStreamXMLFlushRestoresClientToolNames(t *testing.T) {
	s := testRelayServer()
	tm := convert.NewToolMapper([]byte(`{"tools":[{"type":"function","function":{"name":"web.run"}}]}`))
	wire := convert.LegalizeWireName("web.run")
	rec := httptest.NewRecorder()
	// The <tool_call> block is never closed: the extractor's end-of-stream
	// Flush releases the completed call as one synthetic native chunk.
	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-xf","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"<tool_call>"},"finish_reason":null}]}`),
		// The OUTER <tool_call> never closes; the inner <function_call>
		// block is complete, so the end-of-stream Flush releases the call.
		testutilSSE(`{"id":"chatcmpl-xf","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"<function_call><function=` + wire + `><parameter=command>pwd</parameter></function></function_call>"},"finish_reason":null}]}`),
	}, "")
	s.relayStream(context.Background(), rec, strings.NewReader(ss), &relayStats{toolMap: tm}, time.Now())
	body := rec.Body.String()
	if !strings.Contains(body, `"name":"web.run"`) {
		t.Errorf("XML flush chunk did not restore client tool name: %q", truncateStr(body, 400))
	}
	if strings.Contains(body, wire) {
		t.Errorf("XML flush chunk leaked the legalized wire name: %q", truncateStr(body, 400))
	}
}

// TestRelayJSONNativeToolCallKeepsUpstreamStop is the JSON-leg mirror the
// legacy deferred (new in M0 slice 9): a native delta.tool_calls fragment
// plus a terminal upstream finish_reason "stop" keeps "stop" on the
// assembled completion — the sawNativeToolCalls probe decides, and if it
// never fires the alignment block flips the reason to "tool_calls" and this
// test fails.
func TestRelayJSONNativeToolCallKeepsUpstreamStop(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()

	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-jn","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_jn","type":"function","function":{"name":"search","arguments":"{}"}}]},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-jn","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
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
	if len(tcs) != 1 || tcs[0].Function.Name != "search" {
		t.Errorf("native tool call missing from the JSON leg: %s", truncateStr(rec.Body.String(), 400))
	}
	if out.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want stop (a native turn keeps the upstream reason)", out.Choices[0].FinishReason)
	}
	if strings.Contains(rec.Body.String(), `"finish_reason":"tool_calls"`) {
		t.Errorf("native turn was flipped to tool_calls: %s", truncateStr(rec.Body.String(), 400))
	}
}
