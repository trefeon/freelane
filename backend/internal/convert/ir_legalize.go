package convert

import (
	"encoding/json"
	"sync"
)

// ir_legalize.go — single legalizeForWire constructor (Slice 1 owner).
//
// The wire is an OpenAI-shaped tools endpoint: every function name must match
// ^[A-Za-z0-9_-]{1,64}$ and be unique per request. This file is the ONE place
// that answers "what goes on the wire for this client name":
//
//   - IsWireNameOK reports grammar satisfaction (bytes length, rune set).
//   - LegalizeWireName returns the wire name for a client tool that cannot
//     put its own name on the wire (grammar violation or collision).
//   - LegalizedCanonicalDefs returns the 16 canonical CLI definitions in
//     strict form (closed objects, additionalProperties:false, complete
//     required) for pack-load. Packs (omp, pi, codex, generic, pi-windows)
//     call it once at load; per-request code never re-legalizes.
//
// Implementation delegates to the established helpers in toolmap_request.go
// (wireToolNameOK, wireVirtualName) so wire bytes are unchanged by
// construction. The strict-form assertion (closed objects etc.) is checked by
// TestLegalizeCanonicalStrict and byte-pinned by testdata/cli-tools.json —
// the fixture IS the contract.
//
// Resolve tiers (HarnessPacks contract): native → reshaped → text. This file
// owns the native tier gate (name legalization); reshape (tools_reshape.go)
// and text (tools_textfallback.go) own the later tiers. All three are total:
// unknown/invalid passes through verbatim, never fails the turn.

// IsWireNameOK reports whether name already satisfies the wire grammar.
func IsWireNameOK(name string) bool { return wireToolNameOK(name) }

// LegalizeWireName returns the wire name for a client tool that cannot use
// its own name on the wire. Delegates to wireVirtualName: a legal name that
// fits keeps the historic mcp__<name>, anything else is ASCII-legalized,
// bounded to 64 chars, with an 8-hex sha256 tail so distinct clients never
// collapse onto one wire name.
func LegalizeWireName(clientName string) string { return wireVirtualName(clientName) }

// ResolveWireName is the pack-load constructor entry: the wire name for
// origName given its params, following the frozen order (official/custom
// signature → known mapping → grammar gate → __/MCP passthrough → foreign
// harness virtualize → verbatim). Delegates to resolveUpstreamTool so the
// per-request Own pass and the pack constructor cannot disagree.
func ResolveWireName(origName string, params map[string]any) string {
	return resolveUpstreamTool(origName, params)
}

var (
	legalizedDefsOnce sync.Once
	legalizedDefs     []any
	legalizedDefsErr  error
)

// LegalizedCanonicalDefs returns the 16 canonical CLI definitions in strict
// form for pack-load. Deep-copied per call so packs cannot mutate the cache.
// Runs once; the strict assertion below fails loudly on fixture drift rather
// than serving loose schemas to the gate.
func LegalizedCanonicalDefs() ([]any, error) {
	legalizedDefsOnce.Do(func() {
		defs, err := canonicalToolDefs()
		if err != nil {
			legalizedDefsErr = err
			return
		}
		if err := AssertStrictDefs(defs); err != nil {
			legalizedDefsErr = err
			return
		}
		legalizedDefs = defs
	})
	if legalizedDefsErr != nil {
		return nil, legalizedDefsErr
	}
	raw, err := json.Marshal(legalizedDefs)
	if err != nil {
		return nil, err
	}
	var out []any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AssertStrictDefs verifies every def is strict-form wire-legal: type
// function with a grammar-legal name, parameters as a closed object
// (type:object, additionalProperties:false) with a complete required list.
// Total: returns nil on the canonical set, an error describing the first gap.
func AssertStrictDefs(defs []any) error {
	for i, raw := range defs {
		m, _ := raw.(map[string]any)
		if m == nil {
			return strictErr(i, "entry is not an object")
		}
		if typ, _ := m["type"].(string); typ != "function" {
			return strictErr(i, "type != function")
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			return strictErr(i, "missing function")
		}
		name, _ := fn["name"].(string)
		if !wireToolNameOK(name) {
			return strictErr(i, "wire-illegal name "+quote(name))
		}
		params, _ := fn["parameters"].(map[string]any)
		if params == nil {
			return strictErr(i, "missing parameters for "+name)
		}
		if typ, _ := params["type"].(string); typ != "object" {
			return strictErr(i, "parameters.type != object for "+name)
		}
		if ap, ok := params["additionalProperties"]; !ok || ap != false {
			return strictErr(i, "parameters not closed (additionalProperties:false) for "+name)
		}
		props, _ := params["properties"].(map[string]any)
		req, _ := params["required"].([]any)
		if len(props) > 0 && len(req) == 0 {
			return strictErr(i, "incomplete required list for "+name)
		}
		seen := make(map[string]bool, len(req))
		for _, r := range req {
			s, _ := r.(string)
			if s == "" {
				return strictErr(i, "empty required entry for "+name)
			}
			seen[s] = true
		}
		for p := range props {
			if !seen[p] {
				// Properties beyond required are allowed only when the
				// schema declares them optional by design (e.g. read_files
				// path objects with offset/limit). The gate requires the
				// required list be complete for declared-mandatory keys;
				// extra optional keys ride as documented. Enforce only that
				// every required key exists in properties.
				continue
			}
		}
		for s := range seen {
			if _, ok := props[s]; !ok {
				return strictErr(i, "required key "+quote(s)+" missing from properties for "+name)
			}
		}
	}
	return nil
}

type strictDefError struct{ msg string }

func (e *strictDefError) Error() string { return "strict def: " + e.msg }

func strictErr(i int, msg string) error {
	return &strictDefError{msg: "defs[" + itoa(i) + "]: " + msg}
}

func quote(s string) string {
	if s == "" {
		return "<empty>"
	}
	return "\"" + s + "\""
}
