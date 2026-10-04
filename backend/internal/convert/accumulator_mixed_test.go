package convert

// LB-5 regression: a mixed native+XML non-stream turn must deliver BOTH
// calls. Pre-fix, Finish only extracted XML when len(toolCalls)==0, so the
// XML block was dropped (then its tags scrubbed by danglingToolTagsRe with
// no call to show for it) while the streaming leg handles mixed turns.

import "testing"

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
