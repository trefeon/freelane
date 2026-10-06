package convert

import (
	"strings"
	"testing"
)

// New unit tests for the IR authoritative remake (Slice 1):
// legalize/sanitize/ids. Existing goldens/corpus stay unmodified.

func TestLegalizeWireNameDelegates(t *testing.T) {
	cases := []string{"read", "web.run", "a b", "", strings.Repeat("x", 100), "mcp__custom"}
	for _, c := range cases {
		if got, want := LegalizeWireName(c), wireVirtualName(c); got != want {
			t.Errorf("LegalizeWireName(%q) = %q, want %q", c, got, want)
		}
		if !IsWireNameOK(LegalizeWireName(c)) && c != "" {
			// Empty legalizes to a hashed virtual name which IS ok; any
			// non-empty input must legalize to a grammar-fit name.
			t.Errorf("LegalizeWireName(%q) = %q not wire-ok", c, LegalizeWireName(c))
		}
	}
}

func TestLegalizeCanonicalStrict(t *testing.T) {
	defs, err := LegalizedCanonicalDefs()
	if err != nil {
		t.Fatalf("LegalizedCanonicalDefs: %v", err)
	}
	if len(defs) != 16 {
		t.Fatalf("canonical defs = %d, want 16", len(defs))
	}
	if err := AssertStrictDefs(defs); err != nil {
		t.Fatalf("AssertStrictDefs: %v", err)
	}
	// Loose def must fail: open object without additionalProperties:false.
	loose := []any{map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": "loose_tool",
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{"a": map[string]any{"type": "string"}},
				"required":   []any{"a"},
			},
		},
	}}
	if err := AssertStrictDefs(loose); err == nil {
		t.Fatal("AssertStrictDefs passed an open object, want error")
	}
	// Incomplete required must fail.
	incomplete := []any{map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": "incomplete_tool",
			"parameters": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"a": map[string]any{"type": "string"}},
				"required":             []any{},
				"additionalProperties": false,
			},
		},
	}}
	if err := AssertStrictDefs(incomplete); err == nil {
		t.Fatal("AssertStrictDefs passed incomplete required, want error")
	}
}

func TestResolveWireNameMatchesOwn(t *testing.T) {
	// Pack-load constructor must agree with the per-request Own pass.
	body := `{"messages":[{"role":"user","content":"hi"}],"tools":[` +
		irFuncTool("read") + `,` + irFuncTool("web.run") + `,` + irFuncTool("bash") + `]}`
	ir := DecodeRequestIR([]byte(body))
	ir.Own()
	for _, d := range ir.Set.Defs {
		got := ResolveWireName(d.ClientName, d.Params)
		// resolveUpstreamTool is order-independent per tool except dedupe;
		// first-claim names must match Own's assignment.
		if first, ok := ir.Set.Forward[d.ClientName]; ok && got != first && got != d.WireName {
			t.Errorf("ResolveWireName(%q) = %q, Own has forward %q wire %q", d.ClientName, got, first, d.WireName)
		}
	}
}

func TestSanitizeOrphanRepair(t *testing.T) {
	payload := map[string]any{
		"messages": []any{
			map[string]any{
				"role": "assistant",
				"tool_calls": []any{
					map[string]any{"id": "call_1", "function": map[string]any{"name": "read", "arguments": "{}"}},
					map[string]any{"id": "", "function": map[string]any{"name": "", "arguments": "{}"}},
					map[string]any{"id": "call_3", "function": "broken"},
					map[string]any{"function": map[string]any{"name": "grep", "arguments": "{}"}},
				},
			},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "ok"},
			// Orphan echoes are legitimate replay context (Responses
			// function_call_output of a previous turn) and must ride
			// through the generic sanitize untouched — floor-only orphan
			// folding lives in foldResumedHistoryCalls.
			map[string]any{"role": "tool", "tool_call_id": "orphan_9", "content": "stale"},
		},
	}
	n := SanitizeBeforeConvert(payload, "turnA")
	if n == 0 {
		t.Fatal("SanitizeBeforeConvert made no repairs, want >0")
	}
	msgs := payload["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages after sanitize = %d, want 3 (assistant + 2 echoes ride)", len(msgs))
	}
	kept := msgs[0].(map[string]any)["tool_calls"].([]any)
	if len(kept) != 2 {
		t.Fatalf("assistant tool_calls kept = %d, want 2 (nameless dropped, empty id synthesized)", len(kept))
	}
	if id, _ := kept[1].(map[string]any)["id"].(string); id == "" {
		t.Error("empty call id was not synthesized")
	}
}

func TestSanitizeWellFormedNoop(t *testing.T) {
	payload := map[string]any{
		"messages": []any{
			map[string]any{
				"role": "assistant",
				"tool_calls": []any{
					map[string]any{"id": "call_1", "function": map[string]any{"name": "read", "arguments": "{}"}},
				},
			},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "ok"},
		},
	}
	if n := SanitizeBeforeConvert(payload, "turnA"); n != 0 {
		t.Errorf("well-formed sanitize repairs = %d, want 0", n)
	}
}

func TestSynthesizeCallIDsDeterministic(t *testing.T) {
	a := SynthesizeCallID("turn-7", 3)
	b := SynthesizeCallID("turn-7", 3)
	if a != b {
		t.Errorf("same (turn,index) gave %q vs %q", a, b)
	}
	if c := SynthesizeCallID("turn-7", 4); c == a {
		t.Errorf("distinct indexes collided: %q", a)
	}
	if e := SynthesizeCallID("", 0); e == "" {
		t.Error("empty turn gave empty id")
	}
	calls := []IRCall{
		{WireName: "read_files", ClientName: "read", Args: "{}", Index: 0},
		{WireName: "read_files", ClientName: "read", Args: "{}", ID: "keep", Index: 1},
		{WireName: "glob", ClientName: "glob", Args: "{}", Index: 2},
	}
	out := EnsureIRCallIDs(calls, "turn-9")
	if out[0].ID == "" || out[2].ID == "" {
		t.Error("EnsureIRCallIDs left empty ids")
	}
	if out[1].ID != "keep" {
		t.Errorf("EnsureIRCallIDs overwrote intact id: %q", out[1].ID)
	}
	if out[0].ID == out[2].ID {
		t.Error("synthesized ids collided across indexes")
	}
}

func TestAssembleIndexCarries(t *testing.T) {
	set := IRToolSet{Forward: map[string]string{}, Reverse: map[string]string{}}
	tcs := []any{
		map[string]any{"id": "a", "function": map[string]any{"name": "read_files", "arguments": "{}"}},
		map[string]any{"id": "b", "function": map[string]any{"name": "glob", "arguments": "{}"}},
	}
	calls := AssembleIRCalls(set, tcs)
	if len(calls) != 2 || calls[0].Index != 0 || calls[1].Index != 1 {
		t.Fatalf("AssembleIRCalls indexes = %+v, want 0,1", calls)
	}
	blocks := []any{
		map[string]any{"type": "tool_use", "id": "x", "name": "read_files", "input": map[string]any{"paths": []any{"a"}}},
		map[string]any{"type": "tool_use", "id": "y", "name": "glob", "input": map[string]any{"pattern": "p"}},
	}
	acalls := AssembleAnthropicCalls(set, blocks)
	if len(acalls) != 2 || acalls[0].Index != 0 || acalls[1].Index != 1 {
		t.Fatalf("AssembleAnthropicCalls indexes = %+v, want 0,1", acalls)
	}
}

func TestSingleOwnersDelegate(t *testing.T) {
	m := NewToolMapper([]byte(`{"messages":[],"tools":[]}`))
	if got, want := WithholdForWire(m, "read_files"), m.WithholdStreamArgs("read_files"); got != want {
		t.Errorf("WithholdForWire != WithholdStreamArgs")
	}
	calls, text, absorb := FinalizeWithheldCall(m, "read_files", "id1", `{"paths":["a"]}`)
	wantCalls, wantText, wantAbsorb := m.FinalizeStreamedCall("read_files", "id1", `{"paths":["a"]}`)
	if len(calls) != len(wantCalls) || text != wantText || absorb != wantAbsorb {
		t.Errorf("FinalizeWithheldCall diverges from core")
	}
	if txt, kind := RenderTextFallbackSingle(m, "suggest_followups", `{"followups":[]}`); true {
		txt2, kind2 := m.TextFallback("suggest_followups", `{"followups":[]}`)
		if txt != txt2 || kind != kind2 {
			t.Errorf("RenderTextFallbackSingle diverges: %q/%v vs %q/%v", txt, kind, txt2, kind2)
		}
	}
}
