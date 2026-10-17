// Ported from backend/internal/convert/ir_core_remake_test.go (M0 slice 9).

package convert

import (
	"strings"
	"testing"
)

// Unit tests for the surviving IR core: wire-name legalization, sanitize
// (orphan repair), and call-id synthesis.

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
			// through the generic sanitize untouched.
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
}
