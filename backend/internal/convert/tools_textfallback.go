package convert

import (
	"freebuff-proxy/backend/internal/convert/packs"
	"strings"
)

// Response-leg translation for canonical wire tools the client cannot
// dispatch.
//
// Both families see the canonical CLI definitions on the wire: OMP via the
// floor-only replacement (tools_floor.go), pi via the canonical substitution
// every core pi tool maps onto plus the upstream top-up. The response leg
// already restores client names and reshapes CLI args back to client shape
// (tools_reshape.go), but a call to a canonical tool the client has no
// equivalent for would restore by identity to a CLI name and the dispatcher
// answers "Tool <name> not found" (pi-agent-core/src/agent-loop.ts:2828-2839
// — OMP and pi share the agent loop).
//
// OMP: four of the sixteen have no OMP equivalent AT ALL — verified against
// OMP's live 18.5.0 builtin registry (BUILTIN_TOOL_NAMES: read, bash, edit,
// ast_grep, ast_edit, ask, debug, ida, eval, github, glob, grep, find, lsp,
// checkpoint, rewind, context_notes, new_context, security_scan, task,
// wait, todo, web_search, write, memory_edit, retain, recall, reflect,
// learn, manage_skill, plus hidden yield/goal/think; `find` is a registered
// semantic-search tool since 18.5.0, and hub/browser/computer/inspect_image
// are GONE — a call relayed under any of those answers "Tool <name> not
// found"). A call to one of those restores
// by identity to a CLI name and the OMP dispatcher answers
// "Tool <name> not found" (pi-agent-core/src/agent-loop.ts:2828-2839).
//
// Those calls are therefore never relayed as tool calls: the response leg
// suppresses them and renders the user-facing payload as assistant text
// instead (or absorbs it when there is nothing to show). The invariant is
// "an unroutable floor call never reaches the client as a tool call", so the
// agent loop never takes an undispatchable turn.
//
// Which of the four are renderable is decided by where the payload lives: a
// tool whose ARGUMENTS are the user-facing content renders; a tool that only
// carries a request for a capability the client lacks (report_project_profile
// telemetry, gravity_index discovery) is absorbed. `ask` is deliberately NOT
// a route for suggest_followups: OMP's ask blocks the turn and auto-selects
// on timeout, which corrupts a fire-and-forget suggestion into a forced
// question.
//
// pi: the dispatch surface is its eight built-in tools (read, bash,
// powershell, edit, write, grep, find, ls), so every other canonical name is
// unroutable unless the client itself declared it — a pi extension tool whose
// own name IS the wire name restores by identity and stays a real call
// (piRoutable). Unroutable pi calls render the payload the model wanted to
// act on (todo checklist, search/read/skill request, blocking question) as
// assistant text and absorb telemetry, the same invariant as OMP: an
// unroutable call must never reach the client as a tool call.

// TextFallbackKind classifies how an unroutable floor call is handled.
type TextFallbackKind int

const (
	// TextFallbackNone means ordinary handling (name restore + arg reshape).
	TextFallbackNone TextFallbackKind = iota
	// TextFallbackRender suppresses the call and appends rendered text.
	TextFallbackRender
	// TextFallbackAbsorb suppresses the call with no replacement text.
	TextFallbackAbsorb
)

// textFloorRenderers maps an unroutable floor wire name to its renderer (the
// omp pack's table, packs.OMPTextRenderers). A nil renderer absorbs the call
// (nothing user-facing in the payload). Only floor-family requests consult
// this map: the floor names are required on the wire by the gate, so the
// model can always call them and the response leg is the only place to
// degrade.
var textFloorRenderers = packs.RendererFuncs(packs.OMPTextRenderers())

// piFloorRenderers maps a canonical wire name pi cannot dispatch to its
// renderer (the pi pack's table, packs.PiTextRenderers; nil absorbs).
// Consulted only when the name does NOT restore to a pi-declared tool
// (piRoutable), so an extension that declares, say, its own web_search keeps
// receiving real calls.
var piFloorRenderers = packs.RendererFuncs(packs.PiTextRenderers())

// TextFallback classifies one wire name + arguments for the client family's
// unroutable set (the pack classifier, packs.ClassifyTextFallback). kind is
// TextFallbackNone for every ordinary call. Rendered text is empty for
// TextFallbackAbsorb and for a render whose payload carried nothing
// renderable (callers treat an empty render as an absorb).
func (m ToolMapper) TextFallback(wireName, args string) (string, TextFallbackKind) {
	text, out := packs.ClassifyTextFallback(packsFamilyOf(m.family), wireName, args, m.piRoutable)
	switch out {
	case packs.OutcomeRender:
		return text, TextFallbackRender
	case packs.OutcomeAbsorb:
		return "", TextFallbackAbsorb
	default:
		return "", TextFallbackNone
	}
}

// unroutableRenderer resolves the family renderer for a canonical wire name,
// or reports that the call is ordinary. OMP uses the static floor table (its
// floor wire never carries a name the client declared). pi checks
// routability first, then the pi table: a name that restores to a declared pi
// tool is a real dispatch, not a render.
func (m ToolMapper) unroutableRenderer(wireName string) (func(map[string]any) string, bool) {
	switch m.family {
	case familyOMP:
		render, ok := textFloorRenderers[wireName]
		return render, ok
	case familyPi:
		if m.piRoutable(wireName) {
			return nil, false
		}
		render, ok := piFloorRenderers[wireName]
		return render, ok
	}
	return nil, false
}

// piRoutable reports whether a wire call dispatches on this pi client (the
// pack routability check, packs.Routable): the request leg mapped the wire
// name onto a client tool or the client declared the wire name itself.
func (m ToolMapper) piRoutable(wireName string) bool {
	return packs.Routable(m.upstreamToClient, m.clientTools, wireName)
}

// HasTextFallback reports whether wireName is an unroutable canonical name
// (renderable or absorbable) on this mapper.
func (m ToolMapper) HasTextFallback(wireName string) bool {
	_, ok := m.unroutableRenderer(wireName)
	return ok
}

// ApplyTextFallbacks rewrites an OpenAI-shaped completion for a family
// request: every choices[].message.tool_calls entry naming an unroutable
// canonical tool is removed, the rendered text is appended to the message
// content, and finish_reason flips tool_calls->stop when no call remains.
// Returns whether the completion changed. Unmapped requests are untouched.
func (m ToolMapper) ApplyTextFallbacks(completion map[string]any) bool {
	if m.family == familyNone {
		return false
	}
	changed := false
	for _, choice := range choicesOf(completion) {
		msg, _ := choice["message"].(map[string]any)
		if msg == nil {
			continue
		}
		tcs, _ := msg["tool_calls"].([]any)
		if len(tcs) == 0 {
			continue
		}
		kept := make([]any, 0, len(tcs))
		var text strings.Builder
		choiceChanged := false
		for _, raw := range tcs {
			tc, _ := raw.(map[string]any)
			fn, _ := tc["function"].(map[string]any)
			name, _ := fn["name"].(string)
			args, _ := fn["arguments"].(string)
			rendered, kind := m.TextFallback(name, args)
			if kind == TextFallbackNone {
				kept = append(kept, raw)
				continue
			}
			choiceChanged = true
			if kind == TextFallbackRender {
				text.WriteString(rendered)
			}
		}
		if !choiceChanged {
			continue
		}
		changed = true
		if text.Len() > 0 {
			cur, _ := msg["content"].(string)
			msg["content"] = cur + text.String()
		}
		if len(kept) == 0 {
			delete(msg, "tool_calls")
			if fr, _ := choice["finish_reason"].(string); fr == "tool_calls" {
				choice["finish_reason"] = "stop"
			}
			continue
		}
		msg["tool_calls"] = kept
	}
	return changed
}
