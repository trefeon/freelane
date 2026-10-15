package server

// Regression tests for the 2026-08-31 full-stack review relay fixes:
//   - P2-6: tool calls flushed from an unclosed XML block arrive after the
//     terminal finish_reason "stop"; the relay must append a synthetic
//     empty-delta chunk with finish_reason "tool_calls" before [DONE].
//   - P3: non-streaming /v1/responses drops upstream reasoning_content —
//     it must surface a reasoning output item (stream/non-stream parity).
//   - P3: the end_turn continuation-fragment drop is shared between the
//     chat streaming relay (bytes) and the Responses relay (map): both
//     entry points must stay byte-equivalent.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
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

// TestRelayReviewFixUnclosedXMLNativeGuard pins the relayJSON guard mirror:
// when native tool-call fragments were seen, a terminal "stop" is
// deliberate and no synthetic tool_calls finish is appended even though the
// flush also releases an extracted call.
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

// TestRelayReviewFixResponsesJSONReasoningItem pins stream/non-stream
// parity: a non-streaming /v1/responses completion whose message carries
// upstream reasoning must surface a reasoning output item with the same
// shape the streaming path emits (type reasoning, empty summary,
// reasoning_text content), preceding the message item.
func TestRelayReviewFixResponsesJSONReasoningItem(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string // delta reasoning alias the upstream sends
	}{
		{"reasoning_content", "reasoning_content"},
		{"reasoning", "reasoning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testRelayServer()
			rec := httptest.NewRecorder()
			ss := strings.Join([]string{
				testutilSSE(`{"id":"chatcmpl-rs","choices":[{"index":0,"delta":{"role":"assistant","` + tc.key + `":"thinking hard","content":"answer"},"finish_reason":null}]}`),
				testutilSSE(`{"id":"chatcmpl-rs","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
			}, "")
			s.relayResponsesJSON(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now(), "m", "resp_rs")

			var resp struct {
				Output []map[string]any `json:"output"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("response not JSON: %v: %s", err, truncateStr(rec.Body.String(), 400))
			}
			if len(resp.Output) != 2 {
				t.Fatalf("output = %d items, want reasoning + message: %v", len(resp.Output), resp.Output)
			}
			reasoning, message := resp.Output[0], resp.Output[1]
			if reasoning["type"] != "reasoning" {
				t.Errorf("output[0].type = %v, want reasoning (reasoning must precede the message)", reasoning["type"])
			}
			if summary, ok := reasoning["summary"].([]any); !ok || len(summary) != 0 {
				t.Errorf("reasoning.summary = %v, want empty list", reasoning["summary"])
			}
			content, _ := reasoning["content"].([]any)
			if len(content) != 1 {
				t.Fatalf("reasoning.content = %v, want one reasoning_text part", reasoning["content"])
			}
			part, _ := content[0].(map[string]any)
			if part["type"] != "reasoning_text" || part["text"] != "thinking hard" {
				t.Errorf("reasoning content part = %v, want reasoning_text %q", part, "thinking hard")
			}
			if message["type"] != "message" {
				t.Errorf("output[1].type = %v, want message", message["type"])
			}
			mContent, _ := message["content"].([]any)
			if len(mContent) != 1 {
				t.Fatalf("message.content = %v, want one output_text part", message["content"])
			}
			mPart, _ := mContent[0].(map[string]any)
			if mPart["text"] != "answer" {
				t.Errorf("message text = %v, want answer (reasoning must never become output text)", mPart["text"])
			}
		})
	}
}

// TestRelayReviewFixResponsesJSONNoReasoningItem pins the negative case: a
// completion without any reasoning fields must not gain an empty reasoning
// item.
func TestRelayReviewFixResponsesJSONNoReasoningItem(t *testing.T) {
	s := testRelayServer()
	rec := httptest.NewRecorder()
	ss := strings.Join([]string{
		testutilSSE(`{"id":"chatcmpl-pl","choices":[{"index":0,"delta":{"role":"assistant","content":"plain"},"finish_reason":null}]}`),
		testutilSSE(`{"id":"chatcmpl-pl","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
	}, "")
	s.relayResponsesJSON(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now(), "m", "resp_pl")

	var resp struct {
		Output []map[string]any `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if len(resp.Output) != 1 || resp.Output[0]["type"] != "message" {
		t.Errorf("output = %v, want exactly one message item", resp.Output)
	}
}

// TestRelayReviewFixResponsesStreamEndTurnContinuation pins the Responses
// relay end-to-end on the shared helper: end_turn fragments and their
// argument continuations must never become function_call output items,
// while real calls on other indexes survive with their arguments intact.
func TestRelayReviewFixResponsesStreamEndTurnContinuation(t *testing.T) {
	t.Run("continuation never leaks, real call kept", func(t *testing.T) {
		s := testRelayServer()
		rec := httptest.NewRecorder()
		ss := strings.Join([]string{
			testutilSSE(`{"id":"chatcmpl-ce","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_e","type":"function","function":{"name":"end_turn","arguments":""}}]},"finish_reason":null}]}`),
			testutilSSE(`{"id":"chatcmpl-ce","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]},"finish_reason":null}]}`),
			testutilSSE(`{"id":"chatcmpl-ce","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_r","type":"function","function":{"name":"bash","arguments":"{\"command\":\"pwd\"}"}}]},"finish_reason":null}]}`),
			testutilSSE(`{"id":"chatcmpl-ce","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
		}, "")
		s.relayResponsesStream(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now(), "m", "resp_ce")

		var completed map[string]any
		for _, ev := range collectSSEFrames(t, rec.Body.String()) {
			if ev.data["type"] == "response.completed" {
				completed, _ = ev.data["response"].(map[string]any)
			}
		}
		if completed == nil {
			t.Fatal("response.completed missing")
			return
		}
		out, _ := completed["output"].([]any)
		var calls []map[string]any
		for _, raw := range out {
			if item, ok := raw.(map[string]any); ok && item["type"] == "function_call" {
				calls = append(calls, item)
			}
		}
		if len(calls) != 1 {
			t.Fatalf("function_call items = %d (%v), want exactly the real call", len(calls), out)
		}
		if calls[0]["name"] != "bash" || calls[0]["arguments"] != `{"command":"pwd"}` {
			t.Errorf("function_call = %v, want bash with its arguments", calls[0])
		}
	})

	t.Run("end_turn-only stream relays no function_call items", func(t *testing.T) {
		s := testRelayServer()
		rec := httptest.NewRecorder()
		ss := strings.Join([]string{
			testutilSSE(`{"id":"chatcmpl-eo","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_e","type":"function","function":{"name":"end_turn","arguments":""}}]},"finish_reason":null}]}`),
			testutilSSE(`{"id":"chatcmpl-eo","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]},"finish_reason":null}]}`),
			testutilSSE(`{"id":"chatcmpl-eo","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
		}, "")
		s.relayResponsesStream(context.Background(), rec, strings.NewReader(ss), &relayStats{}, time.Now(), "m", "resp_eo")

		var completed map[string]any
		for _, ev := range collectSSEFrames(t, rec.Body.String()) {
			if ev.data["type"] == "response.completed" {
				completed, _ = ev.data["response"].(map[string]any)
			}
		}
		if completed == nil {
			t.Fatal("response.completed missing")
			return
		}
		out, _ := completed["output"].([]any)
		for _, raw := range out {
			item, _ := raw.(map[string]any)
			if item == nil || item["type"] != "function_call" {
				continue
			}
			t.Errorf("end_turn-only stream leaked function_call item: %v", item)
		}
	})
}

// TestRelayReviewFixContinuationDropMapSemantics pins the helper's map
// contract directly: the stripped index's delta key is deleted when the
// list empties and surviving entries keep their original element type.
func TestRelayReviewFixContinuationDropMapSemantics(t *testing.T) {
	t.Run("sole fragment dropped empties the list", func(t *testing.T) {
		chunk := map[string]any{
			"choices": []any{map[string]any{
				"index": float64(0),
				"delta": map[string]any{
					"role": "assistant",
					"tool_calls": []any{
						map[string]any{"index": float64(0), "function": map[string]any{"arguments": "{}"}},
					},
				},
			}},
		}
		dropped, emptied := dropEndTurnContinuationsInChunk(chunk, map[int]bool{0: true})
		if !dropped || !emptied {
			t.Fatalf("(dropped, emptied) = (%t, %t), want (true, true)", dropped, emptied)
		}
		choice := chunk["choices"].([]any)[0].(map[string]any)
		delta := choice["delta"].(map[string]any)
		if _, ok := delta["tool_calls"]; ok {
			t.Errorf("emptied tool_calls key must be deleted, got %v", delta["tool_calls"])
		}
		if delta["role"] != "assistant" {
			t.Errorf("sibling delta fields must survive, got %v", delta)
		}
		if !reflect.DeepEqual(choice["index"], float64(0)) {
			t.Errorf("choice fields must survive untouched")
		}
	})

	t.Run("non-map entries pass through and keep the list alive", func(t *testing.T) {
		chunk := map[string]any{
			"choices": []any{map[string]any{
				"index": float64(0),
				"delta": map[string]any{
					"tool_calls": []any{
						map[string]any{"index": float64(0), "function": map[string]any{"arguments": "{}"}},
						"kept-as-is", // non-map entries pass through untouched
					},
				},
			}},
		}
		dropped, emptied := dropEndTurnContinuationsInChunk(chunk, map[int]bool{0: true})
		if !dropped || emptied {
			t.Fatalf("(dropped, emptied) = (%t, %t), want (true, false)", dropped, emptied)
		}
		delta := chunk["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		tcs, _ := delta["tool_calls"].([]any)
		if len(tcs) != 1 || tcs[0] != "kept-as-is" {
			t.Errorf("tool_calls = %v, want the untouched non-map entry", tcs)
		}
	})
}

// TestRelayReviewFixRateLimitedLogLevel and
// TestRelayReviewFixCostModeHintMatchesValidator are retired with the pooled
// writeError matrix: the per-code Info/Warn split and the pooled code hints
// died with the pooled transport (docs/decisions/freebuff-removal.md). The
// surviving error writers are pinned by the lane refusal tests.
