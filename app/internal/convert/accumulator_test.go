// Ported from backend/internal/convert/convert_stream_test.go,
// convert_xml_test.go and accumulator_mixed_test.go (M0 slice 7): the suites
// pinning the non-streaming accumulator (NewAccumulator* + Add + Finish).
// The shared test helpers mustJSON/assertJSONEq (xml_test.go) and decode
// (sse_test.go) are reused, not redefined.

package convert

import (
	"bytes"
	"strings"
	"testing"
)

func TestAccumulator(t *testing.T) {
	t.Run("full stream", func(t *testing.T) {
		a := NewAccumulator()
		lines := []string{
			`{"id":"c1","object":"chat.completion.chunk","created":100,"model":"m",` +
				`"choices":[{"index":0,"delta":{"role":"assistant","content":"Hel","reasoning_content":"think "}}]}`,
			`data: {"choices":[{"index":0,"delta":{"content":"lo","reasoning_content":"step"}}]}`, // reason "think step"
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"x\":"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}}]}`,
			`{"choices":[{"index":1,"delta":{"tool_calls":[{"index":1,"id":"call_2","function":{"name":"g","arguments":"{}"}}]}}]}`,
			`{"choices":[{"index":0,"finish_reason":"tool_calls"}]}`,
			`{"choices":[{"index":0,"delta":{"content":""}}]}`, // empty content: no finish change
			`{"id":"c1","model":"m","usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8},"system_fingerprint":"fp"}`,
			`data: [DONE]`,
		}
		for _, line := range lines {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add(%q): %v", line, err)
			}
		}
		out := decode(t, a.Finish())
		if out["id"] != "c1" || out["object"] != "chat.completion" || out["model"] != "m" || out["created"] != float64(100) {
			t.Fatalf("header fields: %v", out)
		}
		if out["system_fingerprint"] != "fp" {
			t.Fatalf("system_fingerprint = %v", out["system_fingerprint"])
		}
		choice := out["choices"].([]any)[0].(map[string]any)
		if choice["index"] != float64(0) || choice["finish_reason"] != "tool_calls" {
			t.Fatalf("choice = %v", choice)
		}
		msg := choice["message"].(map[string]any)
		if msg["role"] != "assistant" || msg["content"] != "Hello" {
			t.Fatalf("message = %v", msg)
		}
		if msg["reasoning_content"] != "think step" {
			t.Fatalf("reasoning_content = %v", msg["reasoning_content"])
		}
		calls := msg["tool_calls"].([]any)
		if len(calls) != 2 {
			t.Fatalf("tool_calls = %v", calls)
		}
		first := calls[0].(map[string]any)
		if first["id"] != "call_1" || first["type"] != "function" ||
			first["function"].(map[string]any)["name"] != "f" ||
			first["function"].(map[string]any)["arguments"] != `{"x":1}` {
			t.Fatalf("tool call 0 = %v", first)
		}
		if calls[1].(map[string]any)["id"] != "call_2" {
			t.Fatalf("tool call 1 = %v", calls[1])
		}
		usage := out["usage"].(map[string]any)
		if usage["prompt_tokens"] != float64(5) || usage["completion_tokens"] != float64(3) || usage["total_tokens"] != float64(8) {
			t.Fatalf("usage = %v", usage)
		}
	})

	t.Run("empty stream zeroed usage", func(t *testing.T) {
		a := NewAccumulator()
		if err := a.Add([]byte("data: [DONE]")); err != nil {
			t.Fatalf("Add: %v", err)
		}
		out := decode(t, a.Finish())
		choice := out["choices"].([]any)[0].(map[string]any)
		if choice["finish_reason"] != "stop" {
			t.Fatalf("finish_reason = %v, want stop", choice["finish_reason"])
		}
		if msg := choice["message"].(map[string]any); msg["content"] != "" {
			t.Fatalf("content = %v", msg["content"])
		}
		usage := out["usage"].(map[string]any)
		for _, k := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
			if usage[k] != float64(0) {
				t.Fatalf("usage[%s] = %v, want 0", k, usage[k])
			}
		}
	})

	t.Run("finish reason last non-empty wins", func(t *testing.T) {
		a := NewAccumulator()
		for _, line := range []string{
			`{"choices":[{"index":0,"finish_reason":"tool_calls"}]}`,
			`{"choices":[{"index":0,"delta":{"content":"x"}}]}`, // no finish_reason
			`{"choices":[{"index":0,"finish_reason":"stop"}]}`,
		} {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add: %v", err)
			}
		}
		out := decode(t, a.Finish())
		if fr := out["choices"].([]any)[0].(map[string]any)["finish_reason"]; fr != "stop" {
			t.Fatalf("finish_reason = %v, want stop", fr)
		}
	})

	t.Run("default ids when missing", func(t *testing.T) {
		a := NewAccumulator()
		if err := a.Add([]byte(`{"choices":[{"index":0,"delta":{"content":"x"}}]}`)); err != nil {
			t.Fatalf("Add: %v", err)
		}
		out := decode(t, a.Finish())
		if id, _ := out["id"].(string); !strings.HasPrefix(id, "chatcmpl-") {
			t.Fatalf("id = %v", out["id"])
		}
		if c, _ := out["created"].(float64); c <= 0 {
			t.Fatalf("created = %v", out["created"])
		}
	})

	t.Run("malformed line errors", func(t *testing.T) {
		a := NewAccumulator()
		if err := a.Add([]byte(`data: {bad`)); err == nil {
			t.Fatal("expected error for malformed chunk")
		}
	})

	t.Run("non-data lines ignored", func(t *testing.T) {
		a := NewAccumulator()
		for _, line := range []string{"", ": keep-alive", "event: message", "id: 1", "retry: 100"} {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add(%q): %v", line, err)
			}
		}
		out := decode(t, a.Finish())
		if msg := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any); msg["content"] != "" {
			t.Fatalf("content = %v", msg["content"])
		}
	})

	t.Run("error chunk in stream returns descriptive error", func(t *testing.T) {
		a := NewAccumulator()
		err := a.Add([]byte(`{"error":{"message":"token rate limit reached","type":"rate_limit"}}`))
		if err == nil {
			t.Fatal("expected error for error chunk")
			return
		}
		if !strings.Contains(err.Error(), "token rate limit reached") {
			t.Fatalf("error %v does not contain message", err)
		}

		a2 := NewAccumulator()
		err2 := a2.Add([]byte(`{"error":"context window exceeded"}`))
		if err2 == nil {
			t.Fatal("expected error for string error chunk")
			return
		}
		if !strings.Contains(err2.Error(), "context window exceeded") {
			t.Fatalf("error %v does not contain message", err2)
		}
	})

	t.Run("finish reason defaults to tool_calls when tool calls present without finish_reason", func(t *testing.T) {
		a := NewAccumulator()
		for _, line := range []string{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"calc","arguments":"{}"}}]}}]}`,
		} {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add: %v", err)
			}
		}
		out := decode(t, a.Finish())
		if fr := out["choices"].([]any)[0].(map[string]any)["finish_reason"]; fr != "tool_calls" {
			t.Fatalf("finish_reason = %v, want tool_calls", fr)
		}
	})

	t.Run("finish reason preserves explicit non-empty reason when tool calls present", func(t *testing.T) {
		a := NewAccumulator()
		for _, line := range []string{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"calc","arguments":"{}"}}]}}]}`,
			`{"choices":[{"index":0,"finish_reason":"length"}]}`,
		} {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add: %v", err)
			}
		}
		out := decode(t, a.Finish())
		if fr := out["choices"].([]any)[0].(map[string]any)["finish_reason"]; fr != "length" {
			t.Fatalf("finish_reason = %v, want length", fr)
		}
	})
}

// TestAccumulatorLaterFragmentToolCall pins the tool-call stitcher: id,
// type and function name may arrive on a LATER fragment (the first one
// carries only arguments); the accumulated arguments concatenate across
// fragments regardless of which fragment carries the metadata. A gap in
// tool-call indices sorts the assembled output by index (the index itself
// is not part of the output shape).
func TestAccumulatorLaterFragmentToolCall(t *testing.T) {
	t.Run("id and name on a later fragment", func(t *testing.T) {
		a := NewAccumulator()
		for _, line := range []string{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"a\":"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_later","type":"function","function":{"name":"fn_later","arguments":"1}"}}]}}]}`,
		} {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add(%q): %v", line, err)
			}
		}
		out := decode(t, a.Finish())
		calls := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["tool_calls"].([]any)
		if len(calls) != 1 {
			t.Fatalf("tool_calls = %v, want 1", calls)
		}
		first := calls[0].(map[string]any)
		if first["id"] != "call_later" || first["type"] != "function" {
			t.Errorf("tool call id/type = %v / %v, want call_later / function", first["id"], first["type"])
		}
		if fn := first["function"].(map[string]any); fn["name"] != "fn_later" || fn["arguments"] != `{"a":1}` {
			t.Errorf("tool call function = %v, want name fn_later args %q", fn, `{"a":1}`)
		}
	})

	t.Run("index gap sorted output", func(t *testing.T) {
		a := NewAccumulator()
		for _, line := range []string{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":3,"id":"c3","function":{"name":"f3","arguments":"{}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"c1","function":{"name":"f1","arguments":"{}"}}]}}]}`,
		} {
			if err := a.Add([]byte(line)); err != nil {
				t.Fatalf("Add: %v", err)
			}
		}
		out := decode(t, a.Finish())
		calls := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["tool_calls"].([]any)
		if len(calls) != 2 {
			t.Fatalf("tool_calls = %v, want 2", calls)
		}
		if id := calls[0].(map[string]any)["id"]; id != "c1" {
			t.Errorf("calls[0].id = %v, want c1 (sorted by index)", id)
		}
		if id := calls[1].(map[string]any)["id"]; id != "c3" {
			t.Errorf("calls[1].id = %v, want c3", id)
		}
	})
}

// TestAccumulatorReasoningOnlyFinish pins a reasoning-only stream: the
// Finish response carries the concatenated reasoning_content while content
// stays empty.
func TestAccumulatorReasoningOnlyFinish(t *testing.T) {
	a := NewAccumulator()
	for _, line := range []string{
		`{"choices":[{"index":0,"delta":{"reasoning_content":"think "}}]}`,
		`{"choices":[{"index":0,"delta":{"reasoning_content":"more"},"finish_reason":"stop"}]}`,
	} {
		if err := a.Add([]byte(line)); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	out := decode(t, a.Finish())
	msg := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "" {
		t.Errorf("content = %v, want empty", msg["content"])
	}
	if msg["reasoning_content"] != "think more" {
		t.Errorf("reasoning_content = %v, want 'think more'", msg["reasoning_content"])
	}
}

// M0 slice 7 port note: this test is byte-identical to the legacy suite
// except the fold mode is now passed explicitly —
// NewAccumulatorOpts(Options{ReasoningInContent: "think"}) replaces the
// legacy t.Setenv("REASONING_IN_CONTENT", "true") + NewAccumulator (no
// config env read is ported yet). Every assertion is unchanged.
func TestAccumulatorReasoningInContent(t *testing.T) {
	a := NewAccumulatorOpts(Options{ReasoningInContent: "think"})
	for _, line := range []string{
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"Hel","reasoning_content":"think "}}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"lo","reasoning_content":"more"},"finish_reason":"stop"}]}`,
	} {
		if err := a.Add([]byte(line)); err != nil {
			t.Fatalf("Add(%q): %v", line, err)
		}
	}
	out := decode(t, a.Finish())
	msg := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "\x3cthink>think more\x3c/think>Hello" {
		t.Errorf("content = %v, want folded reasoning before text", msg["content"])
	}
	if msg["reasoning_content"] != "think more" {
		t.Errorf("reasoning_content = %v, want preserved", msg["reasoning_content"])
	}
}

func TestAccumulatorReasoningToolCallFallback(t *testing.T) {
	a := NewAccumulator()
	line := `{"choices":[{"index":0,"delta":{"content":"","reasoning_content":"Thinking... I should run command:\n<tool_call>\n<function=bash>\n<parameter=command>pwd</parameter>\n</function>\n</tool_call>"}}]}`
	if err := a.Add([]byte(line)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	out := decode(t, a.Finish())
	choice := out["choices"].([]any)[0].(map[string]any)
	msg := choice["message"].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Errorf("finish_reason = %v, want 'tool_calls'", choice["finish_reason"])
	}
	calls, ok := msg["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("tool_calls = %v, want 1 tool call", msg["tool_calls"])
	}
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "bash" {
		t.Errorf("fn name = %v, want 'bash'", fn["name"])
	}
}

func TestAccumulatorXMLToolCallFinish(t *testing.T) {
	a := NewAccumulator()
	line := `{"choices":[{"index":0,"delta":{"content":"<tool_call>\n<function=bash>\n<parameter=command>ls -la</parameter>\n</function>\n</tool_call>"}}]}`
	if err := a.Add([]byte(line)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	out := decode(t, a.Finish())
	choice := out["choices"].([]any)[0].(map[string]any)
	msg := choice["message"].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Errorf("finish_reason = %v, want 'tool_calls'", choice["finish_reason"])
	}
	calls, ok := msg["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("tool_calls = %v, want 1 tool call", msg["tool_calls"])
	}
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "bash" {
		t.Errorf("fn name = %v, want 'bash'", fn["name"])
	}
}

func TestAccumulator_ToolCallInsideThinkTagFallback(t *testing.T) {
	a := NewAccumulator()
	chunk := `{"choices":[{"index":0,"delta":{"content":"","reasoning_content":"Thinking about what to do...\n<tool_call>\n<function=bash>\n<parameter=command>ls -la</parameter>\n</function>\n</tool_call>"}}]}`
	if err := a.Add([]byte(chunk)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	raw := a.Finish()
	out := decode(t, raw)
	choice := out["choices"].([]any)[0].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Errorf("finish_reason = %v, want 'tool_calls'", choice["finish_reason"])
	}
	msg := choice["message"].(map[string]any)
	if msg["content"] != nil {
		t.Errorf("content = %v, want nil", msg["content"])
	}
	if !bytes.Contains(raw, []byte(`"content":null`)) {
		t.Errorf("raw JSON expected '\"content\":null', got: %s", string(raw))
	}
	rc, _ := msg["reasoning_content"].(string)
	if strings.Contains(rc, "<tool_call>") || strings.Contains(rc, "</tool_call>") {
		t.Errorf("reasoning_content still contains tool_call tags: %q", rc)
	}
	if !strings.Contains(rc, "Thinking about what to do...") {
		t.Errorf("reasoning_content missing thought prefix: %q", rc)
	}
	calls, ok := msg["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("tool_calls = %v, want 1 tool call", msg["tool_calls"])
	}
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "bash" {
		t.Errorf("fn name = %v, want 'bash'", fn["name"])
	}
	if fn["arguments"] != `{"command":"ls -la"}` {
		t.Errorf("fn arguments = %v, want '{\"command\":\"ls -la\"}'", fn["arguments"])
	}
}

func TestAccumulator_AssistantToolCallContentNull(t *testing.T) {
	a := NewAccumulator()
	chunks := []string{
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_99","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"main.go\"}"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"content":""}}]}`,
		`{"choices":[{"index":0,"finish_reason":"tool_calls"}]}`,
	}
	for _, chunk := range chunks {
		if err := a.Add([]byte(chunk)); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	raw := a.Finish()
	if !bytes.Contains(raw, []byte(`"content":null`)) {
		t.Fatalf("expected output to contain '\"content\":null', got: %s", string(raw))
	}
	out := decode(t, raw)
	choice := out["choices"].([]any)[0].(map[string]any)
	msg := choice["message"].(map[string]any)
	if msg["content"] != nil {
		t.Errorf("msg.content = %v, want nil", msg["content"])
	}
	calls := msg["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("len(tool_calls) = %d, want 1", len(calls))
	}
}

// LB-5 regression: a mixed native+XML non-stream turn must deliver BOTH
// calls. Pre-fix, Finish only extracted XML when len(toolCalls)==0, so the
// XML block was dropped (then its tags scrubbed by danglingToolTagsRe with
// no call to show for it) while the streaming leg handles mixed turns.
func TestAccumulatorMixedNativeAndXMLFinish(t *testing.T) {
	a := NewAccumulator()
	native := `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_native","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"main.go\"}"}}]}}]}`
	if err := a.Add([]byte(native)); err != nil {
		t.Fatalf("Add native: %v", err)
	}
	xml := `{"choices":[{"index":0,"delta":{"content":"checking:\n<tool_call>\n<function=bash>\n<parameter=command>ls -la</parameter>\n</function>\n</tool_call>"}}]}`
	if err := a.Add([]byte(xml)); err != nil {
		t.Fatalf("Add xml: %v", err)
	}
	out := decode(t, a.Finish())
	choice := out["choices"].([]any)[0].(map[string]any)
	msg := choice["message"].(map[string]any)
	calls, ok := msg["tool_calls"].([]any)
	if !ok || len(calls) != 2 {
		t.Fatalf("tool_calls = %v, want 2 (native + extracted)", msg["tool_calls"])
	}
	got := map[string]bool{}
	for _, c := range calls {
		fn := c.(map[string]any)["function"].(map[string]any)
		got[fn["name"].(string)] = true
	}
	if !got["read_file"] || !got["bash"] {
		t.Errorf("call names = %v, want read_file + bash", got)
	}
	if content, _ := msg["content"].(string); content != "" && containsToolTag(content) {
		t.Errorf("content still carries tool tags: %q", content)
	}
}

func containsToolTag(s string) bool {
	return danglingToolTagsRe.MatchString(s)
}
