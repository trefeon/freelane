package convert

import (
	"encoding/json"
	"os"
	"strings"
)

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

// EchoWireBody emits the wire bytes to the debug log when echo is enabled
// (FREELANE_ECHO_WIRE_BODY=1 or =true). Off by default; never affects bytes.
func EchoWireBody(tag string, wire []byte) {
	if !echoWireEnabled() {
		return
	}
	debugLogWire(tag, wire)
}

func echoWireEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("FREELANE_ECHO_WIRE_BODY")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// debugLogWire pretty-prints the wire body size + head for the echo. Kept
// small: full bodies can be 77KB+ (large system prompts); the echo truncates.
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
