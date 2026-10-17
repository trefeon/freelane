// Ported from backend/internal/server/relay_unclosed_xml_test.go (M0 slice 6).

package gateway

// Regression tests for the 2026-08-31 full-stack review relay fixes:
//   - P2-6: tool calls flushed from an unclosed XML block arrive after the
//     terminal finish_reason "stop"; the relay must append a synthetic
//     empty-delta chunk with finish_reason "tool_calls" before [DONE].
//
// M0 slice 6: the review's remaining cases — TestRelayReviewFixUnclosed
// XMLNativeGuard (landed with relayJSON in relay_json_test.go, slice 7,
// where it drives the streaming relay) and the TestRelayReviewFixResponses
// JSON* reasoning-item pair (Responses surface) — are noted at their homes.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestRelayReviewFixUnclosedXMLFinishToolCalls pins P2-6: an XML tool call
// held by the extractor at stream end is flushed AFTER the terminal chunk,
// so the in-loop stop→tool_calls flip (keyed on xmlCallsSeen at terminal
// time) cannot fire. The stream must still end with a synthetic
// empty-delta chunk reading finish_reason "tool_calls" before [DONE].
// Pre-fix, the last finish_reason the client saw was "stop".
func TestRelayReviewFixUnclosedXMLFinishToolCalls(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()

	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-rx","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"<tool_call>` + "```json\\n{\\\"name\\\":\\\"bash\\\",\\\"arguments\\\":{\\\"command\\\":\\\"pwd\\\"}}\\n```" + `"},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-rx","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
	}, "")

	s.relayStream(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now())
	body := rec.Body.String()

	if !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Fatalf("terminal stop chunk missing: %q", truncateStr(body, 600))
	}
	if !strings.Contains(body, `"name":"bash"`) {
		t.Fatalf("flushed XML call missing: %q", truncateStr(body, 600))
	}

	frames := collectSSEFrames(t, body)
	stopIdx, callsIdx, finishIdx := -1, -1, -1
	for i, f := range frames {
		choices, _ := f.data["choices"].([]any)
		if len(choices) == 0 {
			continue
		}
		choice, _ := choices[0].(map[string]any)
		if choice == nil {
			continue
		}
		if fr, ok := choice["finish_reason"].(string); ok {
			switch fr {
			case "stop":
				stopIdx = i
			case "tool_calls":
				finishIdx = i
			}
		}
		if _, ok := choice["delta"].(map[string]any); ok {
			if _, hasCalls := choice["delta"].(map[string]any)["tool_calls"]; hasCalls {
				callsIdx = i
			}
		}
	}
	if stopIdx < 0 {
		t.Fatal("stop chunk not parsed")
	}
	if callsIdx < 0 {
		t.Fatal("flushed tool_calls chunk not parsed")
	}
	if finishIdx < 0 {
		// The pre-fix failure: the stream ends on "stop" even though fully
		// delivered tool calls followed it.
		t.Fatalf("no synthetic finish_reason tool_calls chunk after flushed calls: %q", truncateStr(body, 600))
	}
	if callsIdx < stopIdx {
		t.Errorf("flushed calls (idx %d) must follow the terminal stop (idx %d)", callsIdx, stopIdx)
	}
	if finishIdx < callsIdx {
		t.Errorf("synthetic finish (idx %d) must follow the flushed calls (idx %d)", finishIdx, callsIdx)
	}
	// The synthetic finish chunk carries an empty delta.
	finChoices, _ := frames[finishIdx].data["choices"].([]any)
	finChoice, _ := finChoices[0].(map[string]any)
	delta, _ := finChoice["delta"].(map[string]any)
	if len(delta) != 0 {
		t.Errorf("synthetic finish delta = %v, want empty", delta)
	}
	// And it lands before the [DONE] terminator.
	doneAt := strings.Index(body, "data: [DONE]")
	finAt := strings.LastIndex(body, `"finish_reason":"tool_calls"`)
	if doneAt < 0 || finAt < 0 || finAt > doneAt {
		t.Errorf("synthetic finish must precede [DONE]: finish@%d done@%d", finAt, doneAt)
	}
}

// TestRelayReviewFixUnclosedXMLLengthReasonIntact pins the guard's scope:
// an upstream "length" terminal is left intact — no synthetic tool_calls
// finish may be appended for a truncated stream.
func TestRelayReviewFixUnclosedXMLLengthReasonIntact(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()

	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-rl","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"<tool_call>` + "```json\\n{\\\"name\\\":\\\"bash\\\",\\\"arguments\\\":{\\\"command\\\":\\\"pwd\\\"}}\\n```" + `"},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-rl","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`),
	}, "")

	s.relayStream(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now())
	body := rec.Body.String()

	if !strings.Contains(body, `"finish_reason":"length"`) {
		t.Errorf("terminal finish_reason length missing: %q", truncateStr(body, 600))
	}
	if strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Errorf("length reason must not be flipped to tool_calls: %q", truncateStr(body, 600))
	}
}
