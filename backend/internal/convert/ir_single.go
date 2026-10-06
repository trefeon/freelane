package convert

import (
	"encoding/json"
	"os"
	"strings"
)

// ir_single.go — the single owners (Slice 1 owner, IR authoritative).
//
// Deferred cutover: the IR decides, annotates, and asserts agreement via
// CheckWire; the JSON appliers remain the byte-emitting path until cutover,
// when both the legacy path and the assertion are deleted together. Until
// then there is exactly ONE of each:
//
//   - NormalizeRequestMappedIR is the ONE request normalize. All callers go
//     through NormalizeRequestMappedOpts; no second normalize may be added.
//   - ApplyFloorAndSubstitute is the ONE floor+substitute. It runs the Emit
//     appliers in their documented order; no caller may invoke
//     SubstituteCanonicalDefinitions / floorOnlyOMP / RegisterFloorFallbacks /
//     RenameMessagesToolCalls / foldResumedHistoryCalls directly.
//   - RenderTextFallbackSingle is the ONE text-fallback renderer. Response
//     legs (chat, streaming withhold+flush, Anthropic, Responses) restore
//     client names/shapes through RenderIRCalls, which funnels every
//     unroutable call through it; no leg may consult the fallback tables
//     directly.
//   - WithholdStreamArgs + FinalizeStreamedCall (tools_reshape.go) is
//     the ONE withhold/flush owner. Server adapters
//     (openai_chunk_pipeline.go reshapeBuffer/reshapeFlush/
//     stripTextFallbackCalls, stream_parity.go noteAnthropicWithhold/finalize)
//     are thin adapters that delegate to it — see ir_withhold.go seam doc.
//   - LegalizedCanonicalDefs (ir_legalize.go) is the ONE wire-def
//     constructor, run once at pack-load (packs: omp, pi, codex, generic,
//     pi-windows).
//
// Wire bytes are byte-identical by construction: the single owners call the
// established appliers in their pre-existing order; the IR only annotates and
// asserts.

// ApplyFloorAndSubstitute runs the floor+substitute Emit appliers in their
// documented order on payload. Family comes from the already-detected mapper
// family (mapper.family set by the caller before invocation).
func ApplyFloorAndSubstitute(payload map[string]any, mapper *ToolMapper) {
	SubstituteCanonicalDefinitions(payload)
	if mapper.family == familyOMP {
		floorOnlyOMP(payload)
		mapper.RegisterFloorFallbacks()
		mapper.RenameMessagesToolCalls(payload)
		foldResumedHistoryCalls(payload)
	}
	mapper.RenameRequestToolChoice(payload)
}

// RenderTextFallbackSingle is the ONE text-fallback renderer: classifies one
// wire call for the mapper's family and returns the rendered text + kind.
// Delegates to ToolMapper.TextFallback so the IR path and the legacy relay
// path (ApplyTextFallbacks, FinalizeStreamedCall, chat-streaming flush) cannot
// disagree: one classifier, every leg.
func RenderTextFallbackSingle(m ToolMapper, wireName, args string) (string, TextFallbackKind) {
	return m.TextFallback(wireName, args)
}

// SanitizeBeforeConvert is the named sanitize stage: orphan call/result
// repair on the normalized payload before ownership. Total — never fails the
// turn; well-formed payloads pass through untouched.
func SanitizeBeforeConvert(payload map[string]any, turn string) int {
	return SanitizeRequestPayload(payload, turn)
}

// EchoWireBody emits the wire bytes to the debug log when echo is enabled
// (FREEBUFF_ECHO_WIRE_BODY=1 or =true). Off by default; never affects bytes.
func EchoWireBody(tag string, wire []byte) {
	if !echoWireEnabled() {
		return
	}
	debugLogWire(tag, wire)
}

func echoWireEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("FREEBUFF_ECHO_WIRE_BODY")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// debugLogWire pretty-prints the wire body size + head for the echo. Kept
// small: full bodies can be 77KB+ (OMP system prompt); the echo truncates.
func debugLogWire(tag string, wire []byte) {
	const head = 4096
	s := string(wire)
	if len(s) > head {
		s = s[:head] + "…<truncated>"
	}
	// Validate it is still JSON before echoing (never panic on debug path).
	var v any
	if err := json.Unmarshal(wire, &v); err != nil {
		s = "<non-JSON wire: " + err.Error() + ">"
	}
	println("[wire-echo]", tag, "bytes=", itoa(len(wire)), s)
}
