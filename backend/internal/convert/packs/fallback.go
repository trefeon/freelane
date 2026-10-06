// Fallback tables: the pre-pack tools_floor.go floor routes and
// tools_textfallback.go unroutable renderers, partitioned by pack. The
// classifier (ClassifyTextFallback) is the pre-pack TextFallback body with
// mapper state passed explicitly (routable callback) so it stays pure.
package packs

import (
	"encoding/json"
	"strings"
)

// Outcome classifies how an unroutable call is handled. It mirrors the
// core's TextFallbackKind one-to-one; the core maps across.
type Outcome int

const (
	// OutcomeNone means ordinary handling (name restore + arg reshape).
	OutcomeNone Outcome = iota
	// OutcomeRender suppresses the call and appends rendered text.
	OutcomeRender
	// OutcomeAbsorb suppresses the call with no replacement text.
	OutcomeAbsorb
)

// RendererKey names one unroutable-call renderer. AbsorbKey absorbs the
// call (nothing user-facing in the payload).
type RendererKey string

const (
	RenderSuggestFollowups RendererKey = "suggest_followups"
	RenderFloatWidget      RendererKey = "render_ui"
	RenderGravityIndex     RendererKey = "gravity_index"
	RenderTodoChecklist    RendererKey = "write_todos"
	RenderMissingWebSearch RendererKey = "web_search"
	RenderMissingReadURL   RendererKey = "read_url"
	RenderMissingSkill     RendererKey = "skill"
	RenderQuestionList     RendererKey = "ask_user"
	// AbsorbKey marks a wire name the response leg suppresses with no
	// replacement text (internal telemetry the user must never see).
	AbsorbKey RendererKey = "absorb"
)

// ompFallbackRoutes routes floor tools the OMP family never declares to
// the OMP equivalent: the model sees all 16 floor defs (gate requirement)
// but OMP dispatches only its own names. list_directory rides arg-verbatim
// (CLI {path} is already valid OMP read shape). The remaining floor names
// with no OMP equivalent at all are handled by the text fallback: the
// response leg suppresses the call and renders its payload as assistant
// text (or absorbs it) instead of relaying a name the OMP dispatcher
// rejects with "not found".
var ompFallbackRoutes = map[string]string{
	// Declared by a full OMP toolset; also registered unconditionally so a
	// trimmed toolset (--tools, PI_NO_INTENT) can never leak a wire-only
	// name: resolution must be total, not dependent on what the client
	// happened to declare. First-claim-wins, so a real mapping still owns
	// the pair.
	"run_terminal_command": "bash",
	"read_files":           "read",
	"str_replace":          "edit",
	"write_file":           "write",
	"code_search":          "grep",
	"glob":                 "glob",
	"write_todos":          "todo",
	"web_search":           "web_search",
	// Never declared by OMP: the floor still rides (gate requirement) and
	// these are the only restore target for the call.
	"ask_user":       "ask",
	"read_url":       "read",
	"list_directory": "read",
	"skill":          "read",
	"gravity_index":  "web_search",
}

// OMPFallbackRoutes returns the OMP pack's wire→client fallback routes.
func OMPFallbackRoutes() map[string]string {
	out := make(map[string]string, len(ompFallbackRoutes))
	for wire, client := range ompFallbackRoutes {
		out[wire] = client
	}
	return out
}

// OMPTextRenderers returns the OMP pack's unroutable renderer keys,
// including the absorbed telemetry name.
func OMPTextRenderers() map[string]RendererKey {
	return map[string]RendererKey{
		"suggest_followups":      RenderSuggestFollowups,
		"render_ui":              RenderFloatWidget,
		"report_project_profile": AbsorbKey,
	}
}

// piTextRenderers maps a canonical wire name pi cannot dispatch to its
// renderer key. Consulted only when the name does NOT restore to a
// pi-declared tool (Routable), so an extension that declares, say, its own
// web_search keeps receiving real calls.
var piTextRenderers = map[string]RendererKey{
	"suggest_followups":      RenderSuggestFollowups,
	"render_ui":              RenderFloatWidget,
	"gravity_index":          RenderGravityIndex,
	"report_project_profile": AbsorbKey,
	"write_todos":            RenderTodoChecklist,
	"web_search":             RenderMissingWebSearch,
	"read_url":               RenderMissingReadURL,
	"ask_user":               RenderQuestionList,
	"skill":                  RenderMissingSkill,
}

// PiTextRenderers returns the pi pack's unroutable renderer keys. The
// pi-windows variant shares this table identically.
func PiTextRenderers() map[string]RendererKey {
	out := make(map[string]RendererKey, len(piTextRenderers))
	for wire, key := range piTextRenderers {
		out[wire] = key
	}
	return out
}

// renderSuggestFollowups turns the clickable followup cards the client would
// have shown into a markdown list of the same prompts.
func renderSuggestFollowups(in map[string]any) string {
	raw, _ := in["followups"].([]any)
	lines := make([]string, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		prompt := strField(m, "prompt")
		if prompt == "" {
			prompt = strField(m, "label")
		}
		if prompt == "" {
			continue
		}
		lines = append(lines, "- "+prompt)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n**Suggested next steps**\n" + strings.Join(lines, "\n")
}

// renderFloatWidget turns a render_ui button into a markdown link. A
// gravity_index link reference carries no URL the proxy can resolve (the
// client runtime substitutes it), so only a plain string link renders as a
// link; otherwise the label is emitted bare.
func renderFloatWidget(in map[string]any) string {
	w, _ := in["widget"].(map[string]any)
	if w == nil {
		return ""
	}
	text := strField(w, "text")
	link := ""
	switch l := w["link"].(type) {
	case string:
		link = l
	case map[string]any:
		link = strField(l, "url")
	}
	switch {
	case link != "" && text != "":
		return "\n\n[" + text + "](" + link + ")"
	case link != "":
		return "\n\n" + link
	case text != "":
		return "\n\n" + text
	}
	return ""
}

// renderGravityIndex states the discovery request the client cannot service,
// so the user still sees what the turn wanted to do. The model's next turn
// sees its own text and can pivot.
func renderGravityIndex(in map[string]any) string {
	action := strField(in, "action")
	if action == "" {
		action = "search"
	}
	note := "\n\n_Gravity Index `" + action + "` is unavailable in this client"
	if query := strField(in, "query"); query != "" {
		note += " (requested: " + query + ")"
	}
	return note + "._"
}

// renderTodoChecklist turns the CLI write_todos state dump into a markdown
// checklist for pi, which has no todo tool: the user still sees the plan the
// turn recorded, and the model's next turn sees the same text.
func renderTodoChecklist(in map[string]any) string {
	todos, _ := in["todos"].([]any)
	lines := make([]string, 0, len(todos))
	for _, t := range todos {
		m, _ := t.(map[string]any)
		if m == nil {
			continue
		}
		title := strField(m, "task")
		if title == "" {
			title = strField(m, "content")
		}
		if title == "" {
			continue
		}
		box := "[ ]"
		if done, _ := m["completed"].(bool); done {
			box = "[x]"
		}
		lines = append(lines, "- "+box+" "+title)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n**Tasks**\n" + strings.Join(lines, "\n")
}

// renderMissingWebSearch states the search request pi cannot service, so the
// user still sees what the turn wanted to do.
func renderMissingWebSearch(in map[string]any) string {
	note := "\n\n_Web search is unavailable in this client"
	if query := strField(in, "query"); query != "" {
		note += " (requested: " + query + ")"
	}
	return note + "._"
}

// renderMissingReadURL states the remote-read request pi cannot service
// (pi's read tool is filesystem-only).
func renderMissingReadURL(in map[string]any) string {
	note := "\n\n_Reading remote URLs is unavailable in this client"
	if url := strField(in, "url"); url != "" {
		note += " (requested: " + url + ")"
	}
	return note + "._"
}

// renderMissingSkill states the skill request pi cannot dispatch as a tool.
func renderMissingSkill(in map[string]any) string {
	note := "\n\n_Skills are unavailable in this client"
	if name := strField(in, "name"); name != "" {
		note += " (requested: " + name + ")"
	}
	return note + "._"
}

// renderQuestionList renders an ask_user question as assistant text: pi has
// no ask tool, so a blocking question can only be asked in the reply and
// answered on the user's next turn.
func renderQuestionList(in map[string]any) string {
	qs, _ := in["questions"].([]any)
	lines := make([]string, 0, len(qs))
	for _, q := range qs {
		qm, _ := q.(map[string]any)
		if qm == nil {
			continue
		}
		text := strField(qm, "question")
		if text == "" {
			continue
		}
		lines = append(lines, "- "+text)
		opts, _ := qm["options"].([]any)
		for _, o := range opts {
			om, _ := o.(map[string]any)
			if om == nil {
				continue
			}
			label := strField(om, "label")
			if label == "" {
				continue
			}
			line := "  - " + label
			if desc := strField(om, "description"); desc != "" {
				line += " — " + desc
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n**Question for you**\n" + strings.Join(lines, "\n")
}

// renderers resolves a renderer key to its implementation (nil = absorb).
func renderers(key RendererKey) func(map[string]any) string {
	switch key {
	case RenderSuggestFollowups:
		return renderSuggestFollowups
	case RenderFloatWidget:
		return renderFloatWidget
	case RenderGravityIndex:
		return renderGravityIndex
	case RenderTodoChecklist:
		return renderTodoChecklist
	case RenderMissingWebSearch:
		return renderMissingWebSearch
	case RenderMissingReadURL:
		return renderMissingReadURL
	case RenderMissingSkill:
		return renderMissingSkill
	case RenderQuestionList:
		return renderQuestionList
	default:
		return nil
	}
}

// RenderText runs the renderer key over parsed args and reports the text.
// ok=false means absorb (nil renderer, or a render whose payload carried
// nothing renderable — callers treat an empty render as an absorb).
func RenderText(key RendererKey, in map[string]any) (text string, ok bool) {
	render := renderers(key)
	if render == nil {
		return "", false
	}
	if in == nil {
		in = map[string]any{}
	}
	text = render(in)
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	return text, true
}

// RendererFuncs builds the wire→render-func table the core's response leg
// consults, from a pack renderer-key table. Nil entries absorb.
func RendererFuncs(table map[string]RendererKey) map[string]func(map[string]any) string {
	out := make(map[string]func(map[string]any) string, len(table))
	for wire, key := range table {
		out[wire] = renderers(key)
	}
	return out
}

// Routable reports whether a wire call dispatches on a pi-family client:
// the request leg mapped the wire name onto a client tool (upstreamToClient
// carries a non-empty client name) or the client declared the wire name
// itself. A name that restores to a declared pi tool is a real dispatch,
// not a render.
func Routable(upstreamToClient map[string]string, clientTools map[string]bool, wireName string) bool {
	if upstreamToClient[wireName] != "" {
		return true
	}
	return clientTools[wireName]
}

// HasUnroutable reports whether wireName is an unroutable canonical name
// (renderable or absorbable) for the pack family. OMP uses the static
// floor table (its floor wire never carries a name the client declared).
// pi checks routability first, then the pi table: a name that restores to
// a declared pi tool is a real dispatch, not a render.
func HasUnroutable(fam TranslateFamily, wireName string, routable func(string) bool) bool {
	switch fam {
	case FamilyOMP:
		_, ok := OMPTextRenderers()[wireName]
		return ok
	case FamilyPi:
		if routable != nil && routable(wireName) {
			return false
		}
		_, ok := piTextRenderers[wireName]
		return ok
	}
	return false
}

// ClassifyTextFallback classifies one wire name + arguments JSON for the
// pack family's unroutable set. text is empty for OutcomeAbsorb and for a
// render whose payload carried nothing renderable (callers treat an empty
// render as an absorb). Unknown/invalid args absorb or render-empty rather
// than failing the turn.
//
// OMP empty-gravity guard: a gravity_index shape with no query source cannot
// ride as web_search (query is strict-required), so it renders the discovery
// note here instead. Query-ful shapes fall through to the web_search reshape
// — the guard is conditional on the args, which is why gravity_index has no
// static entry in the OMP renderer table.
func ClassifyTextFallback(fam TranslateFamily, wireName, args string, routable func(string) bool) (string, Outcome) {
	if fam == FamilyOMP && wireName == "gravity_index" {
		var in map[string]any
		if args != "" {
			_ = json.Unmarshal([]byte(args), &in)
		}
		if gravityQuery(in) == "" {
			return renderGravityIndex(in), OutcomeRender
		}
		return "", OutcomeNone
	}
	var key RendererKey
	var ok bool
	switch fam {
	case FamilyOMP:
		key, ok = OMPTextRenderers()[wireName]
	case FamilyPi:
		if routable != nil && routable(wireName) {
			return "", OutcomeNone
		}
		key, ok = piTextRenderers[wireName]
	default:
		return "", OutcomeNone
	}
	if !ok {
		return "", OutcomeNone
	}
	render := renderers(key)
	if render == nil {
		return "", OutcomeAbsorb
	}
	var in map[string]any
	if args != "" {
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", OutcomeAbsorb
		}
	}
	text := render(in)
	if strings.TrimSpace(text) == "" {
		return "", OutcomeAbsorb
	}
	return text, OutcomeRender
}
