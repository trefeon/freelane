package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"freelane/backend/internal/dashboard"
	"freelane/backend/internal/lanes"
)

// modelRefusalMessage is the admission-gate refusal copy, shared by every
// refusal site so the chat, responses and messages surfaces cannot drift.
// The pooled transport that used to carry these rows was excised with the
// Freebuff-removal workstream (docs/decisions/freebuff-removal.md): the
// served catalog is exactly the keyless lane table, so the copy lists what
// a client can actually send instead of dumping a dead upstream's catalog.
func (s *Server) modelRefusalMessage(rawModel string) string {
	served := s.servedModels()
	if len(served) == 0 {
		return "The model '" + rawModel + "' is not available: this gateway has no lanes registered."
	}
	return "The model '" + rawModel + "' is not available on this gateway. Available models: " + strings.Join(served, ", ")
}

// laneEntries returns every registered lane model that passes MODELS_ALLOW,
// in lane registration order and then declaration order. The allowlist is
// applied to the canonical id and the alias independently: either name may
// be permitted, and a name outside the list must never be advertised.
func (s *Server) laneEntries() []lanes.Entry {
	entries := s.lanes.Models()
	if len(entries) == 0 {
		return nil
	}
	allow := s.cfg.Load().ModelsAllow
	out := make([]lanes.Entry, 0, len(entries))
	for _, e := range entries {
		canonicalOK := allowedByList(e.ID, allow)
		aliasOK := e.Alias != "" && allowedByList(e.Alias, allow)
		if !canonicalOK && !aliasOK {
			continue
		}
		out = append(out, e)
	}
	return out
}

// servedModels returns the ids this gateway actually serves: the canonical
// lane ids and their aliases, filtered by MODELS_ALLOW. Used for the
// /healthz and /metrics counts and the "available: …" model hints in error
// bodies, so nothing advertises an id that would 404.
func (s *Server) servedModels() []string {
	entries := s.laneEntries()
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
		if e.Alias != "" && allowedByList(e.Alias, s.cfg.Load().ModelsAllow) {
			out = append(out, e.Alias)
		}
	}
	return out
}

// servedModelCount reports how many lane models pass MODELS_ALLOW. Mirrors
// the /v1/models row count (one row per canonical lane model).
func (s *Server) servedModelCount() int {
	return len(s.laneEntries())
}

// defaultModel returns the model a request falls back to when it omits one:
// the first served lane model in catalog order, "" when no lane is
// registered. Never models[0] of a dead catalog — there is no dead catalog
// to pick from anymore.
func (s *Server) defaultModel() string {
	if entries := s.laneEntries(); len(entries) > 0 {
		return entries[0].ID
	}
	return ""
}

// modelAllowed reports whether a model may be served: a registered keyless
// lane model, still subject to MODELS_ALLOW — an operator allowlist that
// exempted a whole transport would be a silent bypass (ADR
// docs/decisions/keyless-lanes.md).
func (s *Server) modelAllowed(model string) bool {
	if _, _, isLane := s.lanes.LaneOf(model); !isLane {
		return false
	}
	return allowedByList(model, s.cfg.Load().ModelsAllow)
}

// isUnknownModelID reports whether model is an id the gateway never serves:
// with the pooled transport excised, an id no lane owns is exactly that — a
// 404 "does not exist" to the client. Known-but-refused (allowlist) keeps
// the 400 refusal copy, so the client can tell "never served" from "served
// but not for you".
func (s *Server) isUnknownModelID(model string) bool {
	_, _, isLane := s.lanes.LaneOf(model)
	return !isLane
}

// laneEntryFor resolves a client-sent model id (canonical, alias, or the
// bare upstream id when a single lane owns it) to its lane entry. It matches
// the same ids LaneOf resolves, so the retrieve surface lists exactly what
// the dispatcher can serve — an id that resolves must never 404 on retrieve.
func (s *Server) laneEntryFor(model string) (lanes.Entry, bool) {
	lane, def, ok := s.lanes.LaneOf(model)
	if !ok {
		return lanes.Entry{}, false
	}
	for _, e := range s.lanes.Models() {
		if e.Lane.ID == lane.ID && e.Model.ID == def.ID {
			return e, true
		}
	}
	return lanes.Entry{}, false
}

// allowedByList applies the MODELS_ALLOW allowlist (empty = open).
func allowedByList(model string, allow []string) bool {
	if len(allow) == 0 {
		return true
	}
	for _, id := range allow {
		if id == model {
			return true
		}
	}
	return false
}

// laneCatalogForDashboard renders the served lane table in admin form for
// GET /admin/api/lanes (dashboard.WithLaneCatalog). One row per registered
// lane, in registry order; a model is listed when MODELS_ALLOW admits its
// canonical id or its alias — the exact rule laneEntries applies to the
// /v1/models surface, so the dashboard catalog and the wire catalog cannot
// disagree. A lane whose every model is gated stays listed with an empty
// model slice: the lane exists and serves nothing, which is a fact the
// operator must see rather than an error.
func (s *Server) laneCatalogForDashboard() dashboard.LaneCatalog {
	allow := s.cfg.Load().ModelsAllow
	regs := s.lanes.All()
	out := dashboard.LaneCatalog{Lanes: make([]dashboard.LaneView, 0, len(regs))}
	for _, l := range regs {
		row := dashboard.LaneView{
			BaseURL:    l.BaseURL,
			DirectOnly: l.DirectOnly,
			ID:         l.ID,
			Models:     make([]dashboard.LaneModelView, 0, len(l.Models)),
		}
		for _, m := range l.Models {
			canonical := lanes.Canonical(l.ID, m.ID)
			if !allowedByList(canonical, allow) && !(m.Alias != "" && allowedByList(m.Alias, allow)) {
				continue
			}
			shapes := make([]string, 0, len(m.Shapes))
			for _, sh := range m.Shapes {
				shapes = append(shapes, string(sh))
			}
			efforts := m.Efforts
			if efforts == nil {
				efforts = []string{}
			}
			row.Models = append(row.Models, dashboard.LaneModelView{
				Alias:             m.Alias,
				ContextTokens:     m.ContextTokens,
				ID:                canonical,
				MaxOutputTokens:   m.MaxOutputTokens,
				ReasoningEfforts:  efforts,
				SupportsReasoning: m.Reasoning,
				SupportsStreaming: m.Streaming,
				SupportsTools:     m.Tools,
				SupportsVision:    m.Vision,
				UpstreamID:        m.ID,
				WireShapes:        shapes,
			})
		}
		out.Lanes = append(out.Lanes, row)
	}
	return out
}

// handleModels serves the OpenAI model-list shape over the keyless lane
// table; created is pinned to server start so every entry matches. A lane
// row carries what is true of it — the measured spec-lock numbers and the
// wire shapes a live probe confirmed — never a pool entitlement it does not
// have (ADR docs/decisions/keyless-lanes.md). A Codex client (request
// carrying a client_version query param) instead gets strict ModelInfo rows
// under the {"models": […]} envelope — see codexClientVersion/codexModelRow
// and WIRE-NOTES.md §8.
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	created := s.started.Unix()
	entries := s.laneEntries()
	w.Header().Set("Content-Type", "application/json")
	if codexClientVersion(r) {
		// Codex deserializes strict ModelInfo rows under the {"models": […]}
		// envelope (codex-rs codex-api/src/endpoint/models.rs:70 with the
		// protocol ModelsResponse wrapper, protocol/src/openai_models.rs:745-
		// 750); the {"object":"list","data":…} OpenAI shape errors on the
		// missing `models` field and codex silently falls back to its bundled
		// catalog (reference/agents/codex/WIRE-NOTES.md §8).
		rows := make([]codexModelInfo, 0, len(entries))
		for _, e := range entries {
			rows = append(rows, codexModelRow(e))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": rows})
		return
	}
	rows := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, laneModelRow(e, e.ID, created))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": rows})
}

// codexClientVersion reports whether a /v1/models request comes from Codex:
// codex-rs appends client_version=… to the models URL
// (codex-rs/model-provider/src/models_endpoint.rs:20,31-35 →
// codex-api/src/endpoint/models.rs:31-35), and only that client understands
// the strict ModelInfo shape below. Everything else keeps the OpenAI shape.
func codexClientVersion(r *http.Request) bool {
	return r.URL.Query().Get("client_version") != ""
}

// codexReasoningEffortPreset mirrors codex-rs protocol/src/openai_models.rs
// ReasoningEffortPreset (lines 187-190): an effort rung plus a short human
// description.
type codexReasoningEffortPreset struct {
	Effort      string `json:"effort"`
	Description string `json:"description"`
}

// codexTruncationPolicy mirrors protocol/src/openai_models.rs
// TruncationPolicyConfig (lines 352-360): mode is only bytes/tokens — there
// is no "disabled" variant.
type codexTruncationPolicy struct {
	Mode  string `json:"mode"`
	Limit int64  `json:"limit"`
}

// codexModelInfo mirrors the serde-required ModelInfo fields of codex-rs
// protocol/src/openai_models.rs:392-483: every non-Option field WITHOUT
// #[serde(default)] must be present, plus base_instructions — the legacy-base
// deserializer wrapper rejects any row missing both base_instructions and
// model_messages.instructions_template (openai_models.rs:791-822). A minimal
// {id,…} row fails serde and codex silently falls back to its bundled catalog
// (reference/agents/codex/WIRE-NOTES.md §8), so each fixed value below is
// the minimal honest choice.
type codexModelInfo struct {
	Slug                       string                       `json:"slug"`
	DisplayName                string                       `json:"display_name"`
	SupportedReasoningLevels   []codexReasoningEffortPreset `json:"supported_reasoning_levels"`
	ShellType                  string                       `json:"shell_type"`
	Visibility                 string                       `json:"visibility"`
	SupportedInAPI             bool                         `json:"supported_in_api"`
	Priority                   int                          `json:"priority"`
	SupportVerbosity           bool                         `json:"support_verbosity"`
	TruncationPolicy           codexTruncationPolicy        `json:"truncation_policy"`
	ExperimentalSupportedTools []string                     `json:"experimental_supported_tools"`
	InputModalities            []string                     `json:"input_modalities"`
	BaseInstructions           string                       `json:"base_instructions"`
}

// codexKnownEfforts is the effort-ladder filter set: the fixed rungs
// ReasoningEffort::from_str maps without falling into Custom
// (openai_models.rs:131-146). "max" is a known value — codex's own bundled
// catalog advertises it (app-server/tests/suite/v2/model_list.rs:172-176).
var codexKnownEfforts = map[string]bool{
	"minimal": true, "low": true, "medium": true, "high": true,
	"xhigh": true, "max": true, "ultra": true,
}

// codexReasoningEfforts maps a lane model's measured effort ladder to Codex
// wire presets, filtered to codexKnownEfforts. Models with no measured
// ladder (routes that accept and ignore reasoning_effort) follow the
// convert package's default ladder (backend/internal/convert/effort.go).
// The result is never nil so it marshals as [] and not null — the Vec is
// serde-required.
func codexReasoningEfforts(ladder []string) []codexReasoningEffortPreset {
	if ladder == nil {
		ladder = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"}
	}
	out := make([]codexReasoningEffortPreset, 0, len(ladder))
	for _, e := range ladder {
		if !codexKnownEfforts[e] {
			continue
		}
		out = append(out, codexReasoningEffortPreset{Effort: e, Description: e})
	}
	return out
}

// codexModelRow renders one lane model as a Codex ModelInfo row.
// Fixed-value ground truth: shell_type "unified_exec" (ConfigShellToolType
// has no bash variant — unified_exec/disabled with aliases default/local/
// shell_command, openai_models.rs:302-316), visibility "list"
// (ModelVisibility is list/hide/none — no "managed", openai_models.rs:279-
// 290), support_verbosity is a bool (openai_models.rs:421), truncation_policy
// limit is the lane model's measured context window (ContextWindow falls
// back to DefaultContextWindow), input_modalities text+image matches the
// client's own default (openai_models.rs:168-182), base_instructions "" (we
// ship no model instructions).
func codexModelRow(e lanes.Entry) codexModelInfo {
	return codexModelInfo{
		Slug:                       e.ID,
		DisplayName:                e.ID,
		SupportedReasoningLevels:   codexReasoningEfforts(e.Model.Efforts),
		ShellType:                  "unified_exec",
		Visibility:                 "list",
		SupportedInAPI:             true,
		Priority:                   0,
		SupportVerbosity:           true,
		TruncationPolicy:           codexTruncationPolicy{Mode: "tokens", Limit: int64(e.Model.ContextTokens)},
		ExperimentalSupportedTools: []string{},
		InputModalities:            []string{"text", "image"},
		BaseInstructions:           "",
	}
}
