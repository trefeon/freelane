package convert

// ir_withhold.go — withhold/flush seam (Slice 1 owner).
//
// Single owner: convert/tools_reshape.go
// (ToolMapper.WithholdStreamArgs + ToolMapper.FinalizeStreamedCall).
//
// Server adapters are thin and MUST stay thin:
//
//   - chat streaming: server/openai_chunk_pipeline.go
//     reshapeBuffer / reshapeFlush (arg-reshape withhold) and
//     stripTextFallbackCalls / flushTextFallbacks (unroutable strip). They
//     buffer per tool-call index and finalize through the shared core on the
//     terminal chunk — the same order as the non-streaming legs
//     (fallback → reshape → restore).
//   - Anthropic streaming: server/stream_parity.go noteAnthropicWithhold +
//     finalizeAnthropicWithheld / emitAnthropicWithheld.
//   - Responses streaming: server/stream_parity.go finalizeResponsesWithheld /
//     finalizeOneResponsesWithheld.
//
// Seam rules (frozen for EgressUnify):
//
//  1. Withhold decisions come ONLY from WithholdStreamArgs(wire) — decidable
//     from the wire name alone, before any args byte arrives, gated on
//     ResponseRewrite so unmapped families never buffer.
//  2. Finalize goes ONLY through FinalizeStreamedCall(wire, id, args) — one
//     COMPLETE upstream call in, client calls + optional fallback text out.
//     Unroutable renders as text, never relays; invalid/partial args pass
//     through verbatim, never drop the call.
//  3. Fresh indexes for fan-out extras sit above every observed upstream
//     index; extra ids suffix <id>-fanout-<k>; continuation after a withheld
//     call inherits the recorded wire (adapters must not re-derive it).
//  4. No adapter may invent a second withhold predicate, a second finalize
//     order, or a second text renderer — all three live in convert.
//
// Single-pass streaming + relay overhead budget stay green: adapters relay
// live bytes for unruled calls and buffer only ruled/fallback wires.

// WithholdForWire reports whether fragments for wire must buffer for terminal
// finalize. Adapter entry: delegates to the single owner.
func WithholdForWire(m ToolMapper, wire string) bool { return m.WithholdStreamArgs(wire) }

// FinalizeWithheldCall resolves one complete buffered call. Adapter entry:
// delegates to the single owner.
func FinalizeWithheldCall(m ToolMapper, wire, id, args string) ([]StreamedCall, string, bool) {
	return m.FinalizeStreamedCall(wire, id, args)
}
