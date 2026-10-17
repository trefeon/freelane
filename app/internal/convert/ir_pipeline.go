// Ported from backend/internal/convert/ir_pipeline.go (M0 slice 9).

package convert

import (
	"encoding/json"
)

// ir_pipeline.go — Decode → Own → Emit restructure.
//
// NormalizeRequestMappedIR is the primary request-leg pipeline: it builds
// the IR (Decode), decides wire-name ownership on the IR (Own), runs the
// existing JSON appliers unchanged (the Emit path — byte-identical by
// construction), then asserts the IR and the payload agree (CheckWire).
// NormalizeRequestMappedOpts delegates to it and discards the IR, so every
// existing caller keeps its signature and its bytes.

// wireNameSet returns the wire names the IR predicts on the wire.
func (r *IRRequest) wireNameSet() map[string]bool {
	out := make(map[string]bool, len(r.Set.Defs))
	for _, d := range r.Set.Defs {
		out[d.WireName] = true
	}
	return out
}

// payloadWireNames reads the function names out of payload["tools"].
func payloadWireNames(payload map[string]any) []string {
	tools, ok := payload["tools"].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, t := range tools {
		m, _ := t.(map[string]any)
		if m == nil {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			continue
		}
		if name, _ := fn["name"].(string); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// CheckWire asserts the IR decisions agree with the emitted payload: same
// wire-name set, and the threaded ToolMapper's maps agree with the IR set.
// Disagreements are error diagnostics (bug signals), never request failures —
// the payload on the wire is authoritative.
func (r *IRRequest) CheckWire(payload map[string]any, mapper ToolMapper) {
	want := r.wireNameSet()
	for _, name := range payloadWireNames(payload) {
		if !want[name] {
			r.Diagnostics = append(r.Diagnostics, IRDiagnostic{
				Code: DiagDivergence, Path: "tools",
				Message:  "payload wire name the IR did not predict",
				Severity: SeverityError, From: "", To: name,
			})
		}
		delete(want, name)
	}
	for name := range want {
		r.Diagnostics = append(r.Diagnostics, IRDiagnostic{
			Code: DiagDivergence, Path: "tools",
			Message:  "IR-predicted wire name missing from payload",
			Severity: SeverityError, From: "", To: name,
		})
	}
	for client, wire := range r.Set.Forward {
		if got, ok := mapper.clientToUpstream[client]; ok && got != wire {
			r.Diagnostics = append(r.Diagnostics, IRDiagnostic{
				Code: DiagDivergence, Path: "tools",
				Message:  "mapper forward map disagrees with IR ownership",
				Severity: SeverityError, From: client, To: got,
			})
		}
	}
	for wire, client := range r.Set.Reverse {
		if got, ok := mapper.upstreamToClient[wire]; ok && got != client {
			r.Diagnostics = append(r.Diagnostics, IRDiagnostic{
				Code: DiagDivergence, Path: "tools",
				Message:  "mapper reverse map disagrees with IR ownership",
				Severity: SeverityError, From: wire, To: got,
			})
		}
	}
}

// NormalizeRequestMappedIR is the ONE request normalize: Decode → Sanitize →
// Own → Emit → CheckWire. Wire bytes are emitted ONLY by the single
// wire-name-mapping owner (ApplyWireNameMapping, ir_single.go) in the
// pre-existing applier order; the IR annotates and asserts agreement via
// CheckWire. Sanitize-before-convert (SanitizeBeforeConvert) repairs orphan
// call/result shapes before mapping; echo_wire_body (EchoWireBody) debugs the
// wire.
func NormalizeRequestMappedIR(body []byte, modelOverride string, opts Options) ([]byte, ToolMapper, *IRRequest, error) {
	ir := DecodeRequestIR(body)
	ir.Own()
	mapper := NewToolMapper(body)
	out, err := NormalizeRequestOpts(body, modelOverride, opts)
	if err != nil {
		return nil, ToolMapper{}, ir, err
	}
	// Apply wire-name legalization on top of the normalized body.
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		return out, ToolMapper{}, ir, nil //nolint:NormalizeRequest already validated; unreachable in practice
	}
	mapper.ToUpstream(payload)
	// Sanitize-before-convert: orphan call/result repair before the
	// wire-name mapping owner runs. Total and no-op on well-formed turns.
	_ = SanitizeBeforeConvert(payload, modelOverride)
	// ONE wire-name-mapping owner (ir_single.go): history-call legalization +
	// choice re-pointing, in the documented Emit order. No caller may invoke
	// the appliers below directly.
	ApplyWireNameMapping(payload, &mapper)
	ir.CheckWire(payload, mapper)
	renamed, merr := json.Marshal(payload)
	if merr != nil {
		return out, ToolMapper{}, ir, nil // fall back to unrenamed rather than fail the request
	}
	EchoWireBody("request", renamed)
	return renamed, mapper, ir, nil
}
