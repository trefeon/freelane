// Ported from backend/internal/convert/tools_split_test.go (M0 slice 8).

package convert

import (
	"encoding/json"
	"testing"
)

// Live regression: one arguments string carrying two complete JSON objects
// back to back. The response leg must deliver both operations, never decode
// the first and silently drop the second.
const splitRegressionArgs = `{"path":"skill://using-superpowers"}{"path":"memory://root/memory_summary.md"}`

func TestSplitConcatenatedJSONValues(t *testing.T) {
	t.Run("two-way regression", func(t *testing.T) {
		parts, ok := SplitConcatenatedJSONValues(splitRegressionArgs)
		if !ok {
			t.Fatal("split = false, want 2 parts")
		}
		if len(parts) != 2 {
			t.Fatalf("parts = %d, want 2", len(parts))
		}
		if parts[0] != `{"path":"skill://using-superpowers"}` || parts[1] != `{"path":"memory://root/memory_summary.md"}` {
			t.Fatalf("parts = %q, want the two exact objects", parts)
		}
		for i, p := range parts {
			if !json.Valid([]byte(p)) {
				t.Errorf("part[%d] is not valid JSON: %q", i, p)
			}
		}
	})
	t.Run("three-way", func(t *testing.T) {
		parts, ok := SplitConcatenatedJSONValues(`{"path":"a"}{"path":"b"}{"path":"c"}`)
		if !ok || len(parts) != 3 {
			t.Fatalf("split = (%v, %d), want (true, 3)", ok, len(parts))
		}
		for i, want := range []string{`{"path":"a"}`, `{"path":"b"}`, `{"path":"c"}`} {
			if parts[i] != want {
				t.Errorf("part[%d] = %q, want %q", i, parts[i], want)
			}
		}
	})
	t.Run("whitespace between values still splits", func(t *testing.T) {
		parts, ok := SplitConcatenatedJSONValues(" \n" + `{"a":1}` + "  \t" + `{"b":2}` + "\n")
		if !ok || len(parts) != 2 {
			t.Fatalf("split = (%v, %d), want (true, 2)", ok, len(parts))
		}
	})
	t.Run("braces inside strings do not confuse the split", func(t *testing.T) {
		in := `{"a":"}{"}{"b":2}`
		parts, ok := SplitConcatenatedJSONValues(in)
		if !ok || len(parts) != 2 {
			t.Fatalf("split = (%v, %d), want (true, 2)", ok, len(parts))
		}
		if parts[0] != `{"a":"}{"}` || parts[1] != `{"b":2}` {
			t.Fatalf("parts = %q, want exact reslice", parts)
		}
	})
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"single object unchanged", `{"path":"a"}`},
		{"single array unchanged", `["a","b"]`},
		{"single primitive unchanged", `42`},
		{"empty unchanged", ``},
		{"whitespace-only unchanged", "  \n\t "},
		{"truncated second value unchanged", `{"path":"a"}{"path":`},
		{"trailing garbage unchanged", `{"a":1} garbage`},
		{"leading garbage unchanged", `garbage{"a":1}`},
		{"unclosed first value unchanged", `{"a":1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if parts, ok := SplitConcatenatedJSONValues(tc.in); ok || parts != nil {
				t.Fatalf("split(%q) = (%q, true), want (nil, false) untouched", tc.in, parts)
			}
		})
	}
}
