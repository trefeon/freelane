package convert

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/convert/packs"
	"strings"
)

// Client toolset families whose response leg needs translation beyond the
// name restore every mapped client gets.
//
//   - familyOMP (Oh My Pi): floor-only wire (this file) + OMP-shaped arg
//     reshape + unroutable text fallback (tools_reshape.go,
//     tools_textfallback.go).
//   - familyPi (pi, the upstream OMP forked from): the wire already carries
//     official names with canonical substituted definitions for every pi
//     core tool (read/bash/powershell/edit/write/grep/find/ls all have
//     clientToOfficial entries), so nothing is floored — but responses still
//     need pi-shaped args (read {path}, edit {path, edits[]}, bash
//     {command, timeout}) and pi-unroutable floor calls (write_todos,
//     web_search, ask_user, …) must degrade to text, not relay a name pi's
//     dispatcher answers with "Tool <name> not found".
//
// Live bisect 2026-09-30 (5ac40785): OMP-tools + neutral-system 503s while
// official-tools + the full 77KB OMP system 200s. The gate keys on tool
// DEFINITIONS: any foreign-schema definition riding alongside the floor
// (mcp__ virtualized defs, unmapped customs) trips it. Substitution alone
// is insufficient — the riders must not ride at all. (OMP `find` is not a
// rider: it maps to the official floor name `glob` and restores shape-aware
// to find — see clientToOfficial + fanoutGlobArgs.)
//
// When the client toolset is OMP-family (intent-`i` schemas OMP injects per
// request, the ADVISOR-role `advise` name, or OMP-signature tool names no
// other harness declares), the wire
// carries exactly the 16 canonical CLI definitions plus the end_turn/decide
// pins. Dropped client tools never reach the model, so their calls never
// need restoring; the model fills CLI-shaped args for the floor tools and
// the response leg reshapes them back (ReshapeArgs) + restores names.
//
// Non-family clients are untouched: their custom/virtualized tools keep
// riding with the top-up, exactly as before.
type clientFamily int

const (
	familyNone clientFamily = iota
	familyOMP
	familyPi
)

// ompSignatureNames is the OMP pack's signature-name fingerprint
// (packs.OMPSignatureNames): two or more in one request identifies the
// family even when intent injection is off (PI_NO_INTENT).
var ompSignatureNames = packs.OMPSignatureNames

// detectClientFamily classifies the raw client tools for the translation
// layer via the pack registry (packs.PackFor, priority omp → pi-windows →
// pi → codex → generic). OMP is checked first: a pi-vocabulary-only subset
// (e.g. an OMP session stripped to read/bash/edit/write, or with intent
// tracing off) would otherwise read as pi, and the two families restore
// different arg shapes. Variant and rename-only packs collapse to their
// translate behavior (pi-windows → familyPi, codex/generic → familyNone),
// so every pre-pack outcome is preserved exactly.
func detectClientFamily(tools []any) clientFamily {
	switch packs.PackFor(tools).Name {
	case packs.NameOMP:
		return familyOMP
	case packs.NamePi, packs.NamePiWindows:
		return familyPi
	}
	return familyNone
}

// detectFamilyBody parses raw client tools from a request body for the
// family check. Invalid bodies report familyNone (never translate a family
// on doubt).
func detectFamilyBody(body []byte) clientFamily {
	var payload struct {
		Tools []any `json:"tools"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return familyNone
	}
	return detectClientFamily(payload.Tools)
}

// floorOnlyOMP rewrites payload["tools"] to the 16 canonical CLI definitions
// in fixture order, preserving the end_turn/decide pins already present.
// Non-floor entries (mcp__ virtualizations, unmapped customs) are dropped:
// they would trip the gate, and the model cannot miss tools it was never
// shown. A tool_choice pin naming a dropped wire name is removed
// (the OpenAI default is auto); pins on floor names are left for
// RenameRequestToolChoice, which runs after this pass.
func floorOnlyOMP(payload map[string]any) {
	tools, ok := payload["tools"].([]any)
	if !ok || len(tools) == 0 {
		return
	}
	defs, err := canonicalToolDefs()
	if err != nil || len(defs) == 0 {
		return // fall back to substituted wire rather than fail the request
	}
	var pins []any
	for _, t := range tools {
		m, ok := t.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := m["function"].(map[string]any)
		if !ok {
			continue
		}
		if name, _ := fn["name"].(string); name == "end_turn" || name == "decide" {
			pins = append(pins, t)
		}
	}
	wire := make([]any, 0, len(defs)+len(pins))
	wire = append(wire, defs...)
	wire = append(wire, pins...)
	payload["tools"] = wire
	if tc, ok := payload["tool_choice"].(map[string]any); ok {
		if fn, ok := tc["function"].(map[string]any); ok {
			if name, _ := fn["name"].(string); name != "" {
				keep := false
				for _, t := range wire {
					m, _ := t.(map[string]any)
					f, _ := m["function"].(map[string]any)
					if n, _ := f["name"].(string); n == name {
						keep = true
						break
					}
				}
				if !keep {
					delete(payload, "tool_choice")
				}
			}
		}
	}
}

// foldResumedHistoryCalls neutralizes resumed history tool calls that name
// tools with no wire definition on a floor-only wire. RenameMessagesToolCalls
// maps them onto virtualized names (task -> mcp__task) but floorOnlyOMP
// dropped their definitions, so upstream sees a call to an undeclared tool
// and errors the stream before the tool runs. The wire must therefore carry
// only calls the response leg can restore (declared floor defs restore by
// identity or map, the same joint guarantee live turns rely on).
//
// Each undeclared history call is folded into its assistant message's content
// as quoted text (call name + arguments, plus the matching tool result when
// the echo is present), and the consumed role:tool echo is dropped. A tool
// echo whose tool_call_id matches no surviving assistant call at all
// (compacted-resume orphan) is dropped too: a result with no call is
// meaningless context and risks the same undeclared-tool refusal. Total:
// malformed entries ride through untouched, and a message whose every call
// folds becomes a plain text turn — the turn never breaks.
func foldResumedHistoryCalls(payload map[string]any) {
	tools, ok := payload["tools"].([]any)
	if !ok {
		return
	}
	defs := make(map[string]bool, len(tools))
	for _, t := range tools {
		m, _ := t.(map[string]any)
		if m == nil {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if name, _ := fn["name"].(string); name != "" {
			defs[name] = true
		}
	}
	msgs, ok := payload["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return
	}
	// First pass: fold undeclared calls into assistant text, consuming
	// their echoes' contents. Echo lookup is by id across all messages.
	echoByID := map[string][]int{}
	for i, m := range msgs {
		mm, _ := m.(map[string]any)
		if mm == nil {
			continue
		}
		if role, _ := mm["role"].(string); role != "tool" {
			continue
		}
		if id, _ := mm["tool_call_id"].(string); id != "" {
			echoByID[id] = append(echoByID[id], i)
		}
	}
	consumedEcho := map[int]bool{}
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		if mm == nil {
			continue
		}
		if role, _ := mm["role"].(string); role != "assistant" {
			continue
		}
		tcs, _ := mm["tool_calls"].([]any)
		if len(tcs) == 0 {
			continue
		}
		kept := make([]any, 0, len(tcs))
		var folded []string
		for _, tc := range tcs {
			tcm, _ := tc.(map[string]any)
			if tcm == nil {
				kept = append(kept, tc)
				continue
			}
			fn, _ := tcm["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if name == "" || defs[name] {
				kept = append(kept, tc)
				continue
			}
			line := "[history: previously called `" + name + "` with " + compactArgs(fn) + "]"
			if id, _ := tcm["id"].(string); id != "" {
				for _, ei := range echoByID[id] {
					em, _ := msgs[ei].(map[string]any)
					if em == nil || consumedEcho[ei] {
						continue
					}
					if res := toolEchoText(em); res != "" {
						line += "\n[history: result] " + res
					}
					consumedEcho[ei] = true
				}
			}
			folded = append(folded, line)
		}
		if len(folded) == 0 {
			continue
		}
		appendAssistantText(mm, strings.Join(folded, "\n"))
		if len(kept) == 0 {
			delete(mm, "tool_calls")
		} else {
			mm["tool_calls"] = kept
		}
	}
	// Second pass: drop consumed echoes plus orphan echoes (a tool_call_id
	// matching no surviving assistant call). Survivors are collected after
	// the fold so folded calls never strand their echo here.
	live := map[string]bool{}
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		if mm == nil {
			continue
		}
		if role, _ := mm["role"].(string); role != "assistant" {
			continue
		}
		tcs, _ := mm["tool_calls"].([]any)
		for _, tc := range tcs {
			tcm, _ := tc.(map[string]any)
			if tcm == nil {
				continue
			}
			if id, _ := tcm["id"].(string); id != "" {
				live[id] = true
			}
		}
	}
	kept := msgs[:0]
	for i, m := range msgs {
		mm, _ := m.(map[string]any)
		if mm != nil {
			if role, _ := mm["role"].(string); role == "tool" {
				if consumedEcho[i] {
					continue
				}
				if id, _ := mm["tool_call_id"].(string); id != "" && !live[id] {
					continue
				}
			}
		}
		kept = append(kept, m)
	}
	for i := len(kept); i < len(msgs); i++ {
		msgs[i] = nil
	}
	payload["messages"] = kept
}

// compactArgs renders a history tool call's arguments for the folded text:
// string args ride verbatim, structured args marshal compactly, missing args
// render empty (never a failure).
func compactArgs(fn map[string]any) string {
	args, ok := fn["arguments"]
	if !ok || args == nil {
		return "{}"
	}
	if s, ok := args.(string); ok {
		if s == "" {
			return "{}"
		}
		return s
	}
	if b, err := json.Marshal(args); err == nil {
		return string(b)
	}
	return "{}"
}

// toolEchoText extracts a role:tool message's result content as text: string
// content rides verbatim, structured content marshals compactly.
func toolEchoText(mm map[string]any) string {
	content, ok := mm["content"]
	if !ok || content == nil {
		return ""
	}
	if s, ok := content.(string); ok {
		return s
	}
	if b, err := json.Marshal(content); err == nil {
		return string(b)
	}
	return ""
}

// appendAssistantText appends text to an assistant message's content: string
// content gains a paragraph, null/missing content becomes the text, parts
// content gains a trailing text part. Anything else is replaced (degenerate,
// never observed) so the fold cannot strand a call.
func appendAssistantText(mm map[string]any, text string) {
	switch content := mm["content"].(type) {
	case string:
		if content == "" {
			mm["content"] = text
		} else {
			mm["content"] = content + "\n\n" + text
		}
	case []any:
		mm["content"] = append(content, map[string]any{"type": "text", "text": text})
	default:
		mm["content"] = text
	}
}

// floorFallbacks routes floor tools the OMP family never declares to the
// OMP equivalent (the omp pack's fallback routes,
// packs.OMPFallbackRoutes()): the model sees all 16 floor defs (gate
// requirement) but OMP dispatches only its own names. Floor names with no
// OMP equivalent at all are handled by the text fallback instead of
// relaying a name the OMP dispatcher rejects with "not found".
var floorFallbacks = packs.OMPFallbackRoutes()

// RegisterFloorFallbacks records the fallback routes on the mapper so
// response calls to undeclared floor tools restore + reshape to the OMP
// equivalent. Never overrides a real mapping (first claim wins) — including
// a wire glob claimed by the client's `find`: it restores to `find` with the
// live 18.5.0 find {query, grep_keywords} shape (fanoutGlobArgs), because
// find is a registered dispatch target. Other families keep their own
// find→glob restore (pi dispatches find from its own vocabulary; custom
// clients dispatch their own declared find).
func (m *ToolMapper) RegisterFloorFallbacks() {
	if m.upstreamToClient == nil || m.clientToUpstream == nil {
		return
	}
	for wire, client := range floorFallbacks {
		if _, taken := m.upstreamToClient[wire]; !taken {
			m.upstreamToClient[wire] = client
		}
		if _, taken := m.clientToUpstream[client]; !taken {
			m.clientToUpstream[client] = wire
		}
	}
}
