package convert

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/convert/packs"
	"strconv"
	"strings"
)

// Response-leg argument reshape for client families (tools_floor.go).
//
// The model fills CLI-shaped args per the canonical definitions it was shown
// (OMP: the floor-only wire; pi: the canonical defs every pi core tool maps
// onto); the client dispatcher validates per its own schemas, so CLI-shaped
// args must be reshaped to the client's shape alongside the name restore.
// Keyed by WIRE name and gated on the client family: no other client's relay
// ever reaches these paths.
//
// OMP rules emit the OMP vocabulary (edit {path, old_string, new_string},
// todo op-machine, …); pi rules emit pi's core shapes (read {path[, offset,
// limit]}, edit {path, edits:[{oldText,newText}]}) and only for the wire
// names pi's core toolset maps onto (piReshapeWires) — a pi extension tool
// that happens to be named like a canonical wire name keeps its own args.
//
// Two wire shapes fan out to N calls, order preserved: read_files
// {paths:[...]} becomes one read {path} per entry (OMP and pi alike), and
// str_replace {path, replacements:[...]} becomes one edit per replacement in
// the OMP vocabulary while pi's batch-native edit takes all replacements in
// ONE {path, edits:[{oldText,newText},…]} call. A single path / single
// replacement stays exactly 1:1. Every other rule yields exactly one call.
//
// All rules are total and lossy-documented: unknown shapes pass through
// verbatim rather than failing the turn. Kept scalar drops (grep flags,
// bash background extras, write instructions, web_search depth, read
// offset/limit — OMP only, pi reads keep them —, glob cwd/max_results)
// are documented at each rule; a model-emitted `find`
// name reshapes to the live OMP find {query, grep_keywords} shape (the
// find rule). Whole tools with no CLI equivalent (eval, task, wait, learn,
// manage_skill, new_context, context_notes) never reach the wire at all —
// floorOnlyOMP drops them so the model is never shown them.

// ReshapeArgsFor rewrites CLI-shaped arguments JSON for wireName into the
// OMP client shape. Returns the rewritten JSON and true, or ("", false) when
// no rule applies (caller keeps the args verbatim). Single-first: when the
// wire shape fans out (read_files, str_replace) this returns the FIRST call;
// ReshapeArgsFanout delivers all N.
func (m ToolMapper) ReshapeArgsFor(wireName, args string) (string, bool) {
	outs, ok := m.ReshapeArgsFanout(wireName, args)
	if !ok || len(outs) == 0 {
		return "", false
	}
	return outs[0], true
}

// ReshapeArgsFanout rewrites CLI-shaped arguments JSON for wireName into one
// OMP-shaped arguments JSON per resulting client call, order preserved:
// read_files with N paths yields N read args, str_replace with N
// replacements yields N edit args; every other rule yields exactly one.
// Returns (nil, false) passthrough when no rule applies or the shape carries
// nothing to reshape — the caller keeps the args verbatim, so no call is
// ever dropped by reshaping.
func (m ToolMapper) ReshapeArgsFanout(wireName, args string) ([]string, bool) {
	if m.family == familyNone {
		return nil, false
	}
	resolved := resolveReshapeRule(wireName)
	if _, ok := reshapeRules[resolved]; !ok {
		return nil, false
	}
	// pi reshapes only the wire names its core toolset maps onto: an
	// extension tool declared under a canonical name keeps its own args.
	if m.family == familyPi && !piReshapeWires[resolved] {
		return nil, false
	}
	var in map[string]any
	dec := json.NewDecoder(strings.NewReader(args))
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil || in == nil {
		return nil, false
	}
	// Concatenated tool-call JSON (live: one arguments string carrying two
	// complete objects back to back): the Decode above takes the first value
	// and silently drops the rest, so every operation after the first never
	// runs. Split into parts and reshape each through the same wire rule
	// below, so one glued call becomes N valid calls. Parts without a rule
	// shape ride verbatim — never dropped. Trailing bytes that are not
	// complete values keep the legacy path (reshape the first value).
	if rest := strings.TrimSpace(args[int(dec.InputOffset()):]); rest != "" {
		if parts, ok := SplitConcatenatedJSONValues(args); ok {
			bodies := make([]string, 0, len(parts))
			for _, part := range parts {
				if sub, ok := m.ReshapeArgsFanout(wireName, part); ok && len(sub) > 0 {
					bodies = append(bodies, sub...)
					continue
				}
				bodies = append(bodies, part)
			}
			if len(bodies) >= 2 {
				return bodies, true
			}
		}
	}
	// OMP-vocabulary emission (live 2026-09-30: a turn called OMP-native
	// "read" with OMP-native {path}): the name resolves to a wire rule,
	// but args already in OMP shape must pass through — reshaping them
	// would corrupt valid calls (e.g. read {path} into {path:""}). A
	// wire-name emission always carries wire-schema args (the model fills
	// what it was shown). So an OMP-name call reshapes only when it
	// carries CLI-distinctive keys.
	if resolved != wireName && !packs.HasAnyKey(in, reshapeCliKeys[resolved]) {
		return nil, false
	}
	outs := m.fanoutArgs(resolved, in)
	if len(outs) == 0 {
		return nil, false
	}
	bodies := make([]string, 0, len(outs))
	for _, out := range outs {
		b, err := json.Marshal(out)
		if err != nil {
			return nil, false
		}
		bodies = append(bodies, string(b))
	}
	return bodies, true
}

// piReshapeWires are the wire names pi's core toolset maps onto (the pi
// pack's reshape gate, packs.PiReshapeWires). Only these get pi-shaped args
// back; extension tools under other canonical names are left alone.
var piReshapeWires = packs.PiReshapeWires

// fanoutArgs maps one parsed CLI-shaped arguments object to one shaped map
// per resulting client call (the pack fanout, packs.Fanout). Nil/empty means
// passthrough (never a drop).
func (m ToolMapper) fanoutArgs(resolved string, in map[string]any) []map[string]any {
	return packs.Fanout(packsFamilyOf(m.family), resolved, in, m.family == familyOMP && m.upstreamToClient["glob"] == "find")
}

// HasReshapeRule reports whether wireName has a reshape rule on this
// mapper (floor-only OMP requests only).
func (m ToolMapper) HasReshapeRule(wireName string) bool {
	resolved := resolveReshapeRule(wireName)
	if _, ok := reshapeRules[resolved]; !ok {
		return false
	}
	switch m.family {
	case familyNone:
		return false
	case familyPi:
		return piReshapeWires[resolved]
	}
	return true
}

// resolveReshapeRule maps a response-leg call name to its wire rule (the
// pack resolver, packs.ResolveRule): wire name first, then the OMP client
// name the model may emit instead.
func resolveReshapeRule(name string) string { return packs.ResolveRule(name) }

// reshapeCliKeys lists per-wire-rule argument keys that only exist in the
// CLI schema, never in the OMP shape (the pack table, packs.CliKeys). An
// OMP-vocabulary call carrying none of these is already OMP-shaped and
// passes through untouched.
var reshapeCliKeys = packs.CliKeys

// ReshapeMessageCalls rewrites CLI-shaped arguments to OMP shape for
// non-streaming message.tool_calls entries, keyed by the WIRE name (call
// before FromUpstreamChunk restores names). Single-path and
// single-replacement calls rewrite 1:1 in place; multi-path read_files fans
// out to one entry per path and multi-replacement str_replace to one entry
// per replacement, extras inserted immediately after their parent with
// suffixed ids (<id>-fanout-<k>) so every dispatched call keeps a unique
// identity the client can echo results against. Order is preserved
// throughout. Glued arguments (two complete JSON values back to back) split
// into one entry per value first, each then reshaped. Returns the (possibly
// longer) call list and whether anything changed; entries without a rule keep
// byte-identical args.
func (m ToolMapper) ReshapeMessageCalls(tcs []any) ([]any, bool) {
	if m.family == familyNone {
		return tcs, false
	}
	changed := false
	out := make([]any, 0, len(tcs))
	for _, raw := range tcs {
		out = append(out, raw)
		tc, _ := raw.(map[string]any)
		if tc == nil {
			continue
		}
		fn, _ := tc["function"].(map[string]any)
		if fn == nil {
			continue
		}
		wire, _ := fn["name"].(string)
		args, _ := fn["arguments"].(string)
		if wire == "" || args == "" {
			continue
		}
		// Concatenated tool-call JSON (live: one arguments string carrying
		// two complete objects back to back): split first so one glued call
		// becomes N valid calls, then run each part through the family
		// reshape below — a split part without a rule shape rides verbatim,
		// never dropped. Order preserved throughout.
		parts := []string{args}
		if split, ok := SplitConcatenatedJSONValues(args); ok {
			parts = split
		}
		bodies := make([]string, 0, len(parts))
		reshaped := false
		for _, part := range parts {
			if sub, ok := m.ReshapeArgsFanout(wire, part); ok && len(sub) > 0 {
				bodies = append(bodies, sub...)
				reshaped = true
				continue
			}
			bodies = append(bodies, part)
		}
		if len(parts) == 1 && !reshaped {
			continue
		}
		fn["arguments"] = bodies[0]
		changed = true
		for k, body := range bodies[1:] {
			extra := make(map[string]any, len(tc)+1)
			for key, val := range tc {
				extra[key] = val
			}
			extraFn := make(map[string]any, len(fn)+1)
			for key, val := range fn {
				extraFn[key] = val
			}
			extraFn["arguments"] = body
			extra["function"] = extraFn
			if id, _ := tc["id"].(string); id != "" {
				extra["id"] = id + "-fanout-" + strconv.Itoa(k+1)
			}
			out = append(out, extra)
		}
	}
	return out, changed
}

// ReshapeCompletionCalls fans out + reshapes CLI-shaped args across every
// choice's message.tool_calls in a completion object, in place. Non-streaming
// legs (chat, Anthropic, Responses) call this BEFORE FromUpstreamChunk
// restores names — the rules key on the wire name. Returns whether anything
// changed.
func (m ToolMapper) ReshapeCompletionCalls(completion map[string]any) bool {
	if m.family == familyNone {
		return false
	}
	rawChoices, ok := completion["choices"].([]any)
	if !ok {
		return false
	}
	changed := false
	for _, raw := range rawChoices {
		choice, _ := raw.(map[string]any)
		if choice == nil {
			continue
		}
		msg, _ := choice["message"].(map[string]any)
		if msg == nil {
			continue
		}
		tcs, ok := msg["tool_calls"].([]any)
		if !ok {
			continue
		}
		if expanded, ok := m.ReshapeMessageCalls(tcs); ok {
			msg["tool_calls"] = expanded
			changed = true
		}
	}
	return changed
}

// reshapeRules is the shared single-call reshape table (the pack rules,
// packs.Rules): CLI-shaped args keyed by wire name, every rule total
// (unknown/invalid passes through verbatim, never fails the turn).
var reshapeRules = packs.Rules

// SplitConcatenatedJSONValues is the defensive normalizer for glued tool-call
// arguments: some models emit two complete JSON objects back to back in one
// arguments string (live: {"path":A}{"path":B} in a single call's arguments).
// The response leg otherwise decodes the first value and silently drops the
// rest, so the second operation never runs.
//
// It consumes consecutive top-level JSON values with encoding/json.Decoder
// and returns the exact source slice per value. Parts are returned only when
// two or more complete values consume the whole string ignoring whitespace;
// a single valid JSON value, empty input, and malformed/trailing-garbage
// input all return (nil, false) so the caller keeps the args untouched.
// Stdlib only; no allocation beyond the part substrings.
func SplitConcatenatedJSONValues(args string) ([]string, bool) {
	s := strings.TrimSpace(args)
	if s == "" {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(s))
	var parts []string
	start := 0
	for {
		rest := strings.TrimLeft(s[start:], " \t\r\n")
		if rest == "" {
			break
		}
		start = len(s) - len(rest)
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		end := int(dec.InputOffset())
		if end < start || end > len(s) {
			return nil, false
		}
		parts = append(parts, s[start:end])
		start = end
	}
	if len(parts) < 2 {
		return nil, false
	}
	return parts, true
}

// Client stream parity: terminal reshape/fan-out/fallback for streaming
// Anthropic + Responses relays (Phase 3, UNIVERSAL-GATEWAY-PLAN §6).
//
// The chat relay already withholds CLI-shaped argument fragments per
// tool-call index and injects reshaped wholes on the terminal chunk
// (server/openai_chunk_pipeline.go reshapeBuffer/reshapeFlush). The
// Anthropic and Responses streaming translators relayed delta bytes live
// with no withhold architecture, so OMP/pi turns on those surfaces kept
// CLI-shaped args and undispatchable calls. This file is the shared
// per-call core those translators finalize through: exactly one upstream
// tool call (wire name + complete args JSON) in, client calls + optional
// fallback text out.
//
// The order mirrors the non-streaming legs (ApplyTextFallbacks, then
// ReshapeCompletionCalls, then FromUpstreamChunk restore): fallback first,
// then reshape, then name restore. The ruled set and the fallback set are
// disjoint per family, so the order is defensive, not load-bearing.
//
// Invalid or partial args JSON never drops the call: it falls through to
// the verbatim passthrough (chat-parity: unreshapable buffers flush
// verbatim, no call is ever swallowed).

// StreamedCall is one client-dispatchable call finalized from a buffered
// upstream tool call: the restored client name, the dispatch id, and the
// final args JSON (reshaped or verbatim).
type StreamedCall struct {
	// ID is the dispatch id: the upstream id for the first call, and
	// <id>-fanout-<k> for fan-out extras (mirroring ReshapeMessageCalls),
	// so every dispatched call keeps a unique identity the client echoes
	// results against. Empty when upstream sent no id.
	ID string
	// Name is the restored CLIENT dispatch name.
	Name string
	// Arguments is the final args JSON string.
	Arguments string
}

// WithholdStreamArgs reports whether streaming argument fragments for wire
// must be buffered for terminal finalize instead of relayed live: exactly
// the calls the response leg transforms (reshape-ruled or fallback
// Stripped), gated on ResponseRewrite so unmapped families stay
// byte-identical live streams. Decidable from the wire name alone, before
// any args byte arrives.
func (m ToolMapper) WithholdStreamArgs(wire string) bool {
	if m.family == familyNone {
		return false
	}
	return m.HasReshapeRule(wire) || m.HasTextFallback(wire)
}

// FinalizeStreamedCall resolves one COMPLETE upstream tool call into the
// client calls to emit plus optional fallback text. calls carries the
// dispatchable calls in order (1:1 except fan-out, which yields N);
// text is rendered assistant text replacing a stripped unroutable call
// (empty unless the call rendered); absorb reports a stripped call with
// nothing to show (internal telemetry). A non-absorbed call always yields
// either ≥1 call or non-empty text — never silence.
func (m ToolMapper) FinalizeStreamedCall(wire, id, args string) (calls []StreamedCall, text string, absorb bool) {
	name := m.RestoreName(wire)
	single := func() []StreamedCall {
		return []StreamedCall{{ID: id, Name: name, Arguments: args}}
	}
	// Unroutable names strip first (same order as the non-streaming legs
	// and the chat stream strip): TextFallback absorbs unparseable args,
	// matching ApplyTextFallbacks on the same input — an undispatchable
	// call has no verbatim form worth preserving.
	if rendered, kind := m.TextFallback(wire, args); kind != TextFallbackNone {
		if kind == TextFallbackRender {
			return nil, rendered, false
		}
		return nil, "", true
	}
	// Partial/truncated args never reshape: relay verbatim like the live
	// path would have (chat-parity: unreshapable buffers flush verbatim,
	// no dispatchable call is ever swallowed). Concatenated complete values
	// are the exception: they flow into ReshapeArgsFanout below, which
	// splits and reshapes per part, so one glued call becomes N valid calls
	// exactly like the whole-args legs.
	if !validStreamArgs(args) {
		if _, ok := SplitConcatenatedJSONValues(args); !ok {
			return single(), "", false
		}
	}
	if bodies, ok := m.ReshapeArgsFanout(wire, args); ok && len(bodies) > 0 {
		calls = make([]StreamedCall, 0, len(bodies))
		for k, body := range bodies {
			callID := id
			if k > 0 && id != "" {
				callID = id + "-fanout-" + strconv.Itoa(k)
			}
			calls = append(calls, StreamedCall{ID: callID, Name: name, Arguments: body})
		}
		return calls, "", false
	}
	return single(), "", false
}

// validStreamArgs reports whether args is complete JSON. Empty is invalid
// here (an empty-args call keeps no reshaped form); the caller falls back
// to verbatim passthrough. Uses encoding/json validity only — no schema
// judgment.
func validStreamArgs(args string) bool {
	if args == "" {
		return false
	}
	return json.Valid([]byte(args))
}
