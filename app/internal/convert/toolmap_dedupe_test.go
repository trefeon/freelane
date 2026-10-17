// Ported from backend/internal/convert/toolmap_dedupe_test.go (M0 slice 9).

package convert

import (
	"encoding/json"
	"testing"
)

// TestToolMapperDedupeDuplicateWireNames pins the wire-name uniqueness fix:
// a client that declares the same tool name twice would put two
// identically-named tools on the wire and strict upstreams reject it
// ("Tool names must be unique"). The first occurrence keeps the wire name,
// later ones virtualize; the wire stays name-unique and both names restore
// to the client's original downstream.
func TestToolMapperDedupeDuplicateWireNames(t *testing.T) {
	mkTool := func(name string, param string) map[string]any {
		return map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": "Tool " + name,
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{param: map[string]any{"type": "string"}},
				},
			},
		}
	}
	payload := map[string]any{
		"model":    "deepseek/deepseek-v4-flash",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{
			mkTool("web.run", "url"),
			mkTool("web.run", "url"),
			mkTool("read_file", "path"),
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	norm, mapper, err := NormalizeRequestMapped(body, "")
	if err != nil {
		t.Fatalf("NormalizeRequestMapped: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(norm, &parsed); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	wireTools, ok := parsed["tools"].([]any)
	if !ok {
		t.Fatalf("wire tools not an array: %v", parsed["tools"])
	}
	seen := map[string]bool{}
	for _, wt := range wireTools {
		fn, ok := wt.(map[string]any)["function"].(map[string]any)
		if !ok {
			continue
		}
		name, _ := fn["name"].(string)
		if seen[name] {
			t.Fatalf("duplicate wire name %q in %v", name, wireNamesOf(t, wireTools))
		}
		seen[name] = true
	}
	claimed := LegalizeWireName("web.run")
	virt := LegalizeWireName("web.run#2")
	if got := mapper.RestoreName(claimed); got != "web.run" {
		t.Errorf("RestoreName(%s) = %q, want web.run (first wins)", claimed, got)
	}
	if got := mapper.RestoreName(virt); got != "web.run" {
		t.Errorf("RestoreName(%s) = %q, want web.run (virtualized duplicate)", virt, got)
	}
}

// TestToolMapperWireNameOwnerRoundTrips pins reverse-map OWNERSHIP on
// duplicate declarations: with the wire-name map computed from a raw body
// that NewToolMapper pre-scans, the FIRST occurrence must own the plain wire
// name and the later one must virtualize — and both wire names must restore
// to the client's name. A pre-registered reverse slot must never steal a
// wire name from the tool that actually claimed it.
func TestToolMapperWireNameOwnerRoundTrips(t *testing.T) {
	cases := []struct {
		order   string
		client  []string
		wantOwn map[string]string // wire name -> the client tool that owns it
	}{
		{
			order:   "legal name twice",
			client:  []string{"bash", "bash"},
			wantOwn: map[string]string{"bash": "bash", "mcp__bash": "bash"},
		},
		{
			order:  "illegal name twice",
			client: []string{"web.run", "web.run"},
			wantOwn: map[string]string{
				LegalizeWireName("web.run"):   "web.run",
				LegalizeWireName("web.run#2"): "web.run",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.order, func(t *testing.T) {
			tools := make([]any, 0, len(tc.client))
			for _, name := range tc.client {
				tools = append(tools, map[string]any{
					"type": "function",
					"function": map[string]any{
						"name":       name,
						"parameters": map[string]any{"type": "object"},
					},
				})
			}
			body, err := json.Marshal(map[string]any{
				"model":    "m",
				"messages": []any{map[string]any{"role": "user", "content": "hi"}},
				"tools":    tools,
			})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			norm, mapper, err := NormalizeRequestMapped(body, "")
			if err != nil {
				t.Fatalf("NormalizeRequestMapped: %v", err)
			}
			var parsed map[string]any
			if err := json.Unmarshal(norm, &parsed); err != nil {
				t.Fatalf("unmarshal normalized: %v", err)
			}
			wireTools, _ := parsed["tools"].([]any)
			got := map[string]string{}
			for _, item := range wireTools {
				fn, _ := item.(map[string]any)["function"].(map[string]any)
				name, _ := fn["name"].(string)
				if name == "" {
					continue
				}
				got[name] = mapper.RestoreName(name)
			}
			for wire, owner := range tc.wantOwn {
				if got[wire] != owner {
					t.Errorf("wire %q restores to %q, want %q (client order %v; wire names %v)",
						wire, got[wire], owner, tc.client, wireNamesOf(t, wireTools))
				}
			}
			if len(got) != len(tc.wantOwn) {
				t.Errorf("wire names = %v, want exactly %v", got, tc.wantOwn)
			}
		})
	}
}

// TestToolMapperLegacyFunctionsOwnership covers the legacy `functions` request
// shape: the whitelist converts it to tools[] AFTER NewToolMapper scanned the
// raw body (which carried none), so ToUpstream resolves those wire names on
// the fly. A duplicate declaration must still hand the first occurrence the
// wire name and virtualize the later one, both restoring to the client's name.
func TestToolMapperLegacyFunctionsOwnership(t *testing.T) {
	body := `{"model":"m","messages":[{"role":"user","content":"hi"}],"functions":[` +
		`{"name":"web.run","parameters":{"type":"object"}},` +
		`{"name":"web.run","parameters":{"type":"object"}}]}`
	norm, mapper, err := NormalizeRequestMapped([]byte(body), "")
	if err != nil {
		t.Fatalf("NormalizeRequestMapped: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(norm, &parsed); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	wireTools, _ := parsed["tools"].([]any)
	got := map[string]string{}
	for _, item := range wireTools {
		fn, _ := item.(map[string]any)["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if name == "" {
			continue
		}
		got[name] = mapper.RestoreName(name)
	}
	want := map[string]string{
		LegalizeWireName("web.run"):   "web.run",
		LegalizeWireName("web.run#2"): "web.run",
	}
	for wire, owner := range want {
		if got[wire] != owner {
			t.Errorf("wire %q restores to %q, want %q (wire names %v)", wire, got[wire], owner, wireNamesOf(t, wireTools))
		}
	}
	if len(got) != len(want) {
		t.Errorf("wire names = %v, want exactly %v", got, want)
	}
}

// wireNamesOf lists wire tool names for failure messages.
func wireNamesOf(t *testing.T, wireTools []any) []string {
	t.Helper()
	var out []string
	for _, wt := range wireTools {
		if fn, ok := wt.(map[string]any)["function"].(map[string]any); ok {
			if name, _ := fn["name"].(string); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}
