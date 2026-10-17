// Ported from backend/internal/convert/ir_single.go (M0 slice 9).
// Deltas: EchoWireBody is a documented NO-OP stub (the env-gated wire echo
// lands with the logging/config slice; the app tree never reads the
// environment). Its helpers echoWireEnabled/debugLogWire — which existed only
// to serve that env path — are dropped, along with the encoding/json, os and
// strings imports only they used.

package convert

// ir_single.go — the single owners.
//
//   - NormalizeRequestMappedIR is the ONE request normalize. All callers go
//     through NormalizeRequestMappedOpts; no second normalize may be added.
//   - ApplyWireNameMapping is the ONE wire-name applier. It runs the Emit
//     appliers in their documented order; no caller may invoke
//     RenameMessagesToolCalls / RenameRequestToolChoice directly.
//
// Wire bytes are byte-identical by construction: the single owners call the
// established appliers in their pre-existing order; the IR only annotates and
// asserts.

// ApplyWireNameMapping runs the wire-name Emit appliers in their documented
// order on payload: prior-message tool-call names first, then the request's
// tool_choice pin.
func ApplyWireNameMapping(payload map[string]any, mapper *ToolMapper) {
	mapper.RenameMessagesToolCalls(payload)
	mapper.RenameRequestToolChoice(payload)
}

// SanitizeBeforeConvert is the named sanitize stage: orphan call/result
// repair on the normalized payload before ownership. Total — never fails the
// turn; well-formed payloads pass through untouched.
func SanitizeBeforeConvert(payload map[string]any, turn string) int {
	return SanitizeRequestPayload(payload, turn)
}

// EchoWireBody is a documented NO-OP in this tree: the env-gated wire echo
// (FREELANE_ECHO_WIRE_BODY=1 or =true) lands with the logging/config slice —
// the app tree never reads the environment. Never affects bytes.
func EchoWireBody(tag string, wire []byte) {}
