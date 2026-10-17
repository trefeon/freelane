// Ported from backend/internal/convert/ir_legalize.go (M0 slice 9).

package convert

// ir_legalize.go — the exported wire-name grammar surface.
//
// The wire is an OpenAI-shaped tools endpoint: every function name must match
// ^[A-Za-z0-9_-]{1,64}$ and be unique per request. This file owns the public
// answers; the implementation delegates to the established helpers in
// toolmap_request.go (wireToolNameOK, wireVirtualName) so wire bytes are
// unchanged by construction.

// IsWireNameOK reports whether name already satisfies the wire grammar.
func IsWireNameOK(name string) bool { return wireToolNameOK(name) }

// LegalizeWireName returns the wire name for a client tool that cannot use
// its own name on the wire. Delegates to wireVirtualName: a legal name that
// fits keeps the mcp__<name> form, anything else is ASCII-legalized,
// bounded to 64 chars, with an 8-hex sha256 tail so distinct clients never
// collapse onto one wire name.
func LegalizeWireName(clientName string) string { return wireVirtualName(clientName) }
