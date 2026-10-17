// Ported from backend/internal/convert/ir_wireproof_test.go (M0 slice 9).

package convert

import (
	"encoding/json"
	"testing"
)

// CheckWire agreement over the surviving wire-name paths.
//
// NormalizeRequestMappedIR runs Decode → Own → Emit → CheckWire: the IR Own
// decisions and the JSON appliers must name every wire tool identically. Any
// disagreement surfaces as an ir.divergence diagnostic and fails here — the
// payload on the wire stays authoritative, the IR just has to agree with it.
func TestIRCheckWireAgreement(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "identity legal names",
			body: `{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[` +
				irFuncTool("bash") + `,` + irFuncTool("grep") + `]}`,
		},
		{
			name: "grammar-legalized name",
			body: `{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[` +
				irFuncTool("web.run") + `]}`,
		},
		{
			name: "duplicate wire claim",
			body: `{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[` +
				irFuncTool("web.run") + `,` + irFuncTool("mcp__web_run") + `]}`,
		},
		{
			name: "legalized tool_choice pin",
			body: `{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[` +
				irFuncTool("web.run") + `],` +
				`"tool_choice":{"type":"function","function":{"name":"web.run"}}}`,
		},
		{
			name: "prior-message tool_call names",
			body: `{"model":"m","messages":[{"role":"user","content":"hi"},` +
				`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function",` +
				`"function":{"name":"web.run","arguments":"{}"}}]},` +
				`{"role":"tool","tool_call_id":"call_1","content":"ok"}],"tools":[` +
				irFuncTool("web.run") + `]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wire, mapper, ir, err := NormalizeRequestMappedIR([]byte(tc.body), "", DefaultOptions())
			if err != nil {
				t.Fatalf("NormalizeRequestMappedIR: %v", err)
			}
			for _, d := range ir.Diagnostics {
				if d.Code == DiagDivergence {
					t.Errorf("IR/applier divergence: %s → %s: %s", d.From, d.To, d.Message)
				}
			}
			var parsed map[string]any
			if err := json.Unmarshal(wire, &parsed); err != nil {
				t.Fatalf("unmarshal wire: %v", err)
			}
			seen := map[string]bool{}
			for _, n := range payloadWireNames(parsed) {
				if !IsWireNameOK(n) {
					t.Errorf("wire name %q violates the upstream grammar", n)
				}
				if seen[n] {
					t.Errorf("duplicate wire name %q (strict upstreams reject the whole request)", n)
				}
				seen[n] = true
			}
			// The threaded mapper restores every legalized wire name to a
			// client name the IR set also carries.
			for client, wn := range ir.Set.Forward {
				if got := mapper.RestoreName(wn); got != client {
					t.Errorf("mapper restores %q to %q, IR forwards %q → %q", wn, got, client, wn)
				}
			}
		})
	}
}
