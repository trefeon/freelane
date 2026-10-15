package dashboard

import (
	"encoding/json"
	"net/http"
)

// Lane catalog view (GET /admin/api/lanes): the lane-era replacement for the
// pooled-era overview cards. The dashboard renders two surviving surfaces
// from it — the Overview lane summary and the Models catalog — so the wire
// shape carries every fact both need: the lane identity, its served models,
// and each model's measured spec lock.
//
// The server builds the catalog from the lane registry with MODELS_ALLOW
// already applied (the same rows /v1/models serves, in admin form); this
// package never imports the lane table, so the admin surface keeps its
// additive layering (archtest: dashboard imports config/logring/store/…, not
// lanes). A dashboard built without WithLaneCatalog answers the honest empty
// state — no lanes — never a fabricated row.

// LaneCatalog is the GET /admin/api/lanes answer. Lanes is never null: a
// gateway with no registered lane encodes {"lanes":[]}.
type LaneCatalog struct {
	Lanes []LaneView `json:"lanes"`
}

// LaneView is one lane as the dashboard renders it: identity, endpoint and
// the served models (MODELS_ALLOW applied). A lane whose every model the
// allowlist gates stays listed with an empty Models slice — an operator must
// see the lane exists and currently serves nothing.
type LaneView struct {
	BaseURL    string          `json:"base_url"`
	DirectOnly bool            `json:"direct_only"`
	ID         string          `json:"id"`
	Models     []LaneModelView `json:"models"`
}

// LaneModelView is one served lane model. ID is the canonical
// `<lane>/<upstream-id>` a client sends; UpstreamID is the id the lane's own
// wire carries (what the usage ring and chat traces record), so the
// dashboard can join traffic rows to the catalog without guessing.
type LaneModelView struct {
	Alias             string   `json:"alias,omitempty"`
	ContextTokens     int      `json:"context_tokens"`
	ID                string   `json:"id"`
	MaxOutputTokens   int      `json:"max_output_tokens"`
	ReasoningEfforts  []string `json:"reasoning_efforts"`
	SupportsReasoning bool     `json:"supports_reasoning"`
	SupportsStreaming bool     `json:"supports_streaming"`
	SupportsTools     bool     `json:"supports_tools"`
	SupportsVision    bool     `json:"supports_vision"`
	UpstreamID        string   `json:"upstream_id"`
	WireShapes        []string `json:"wire_shapes"`
}

// WithLaneCatalog wires the lane catalog the dashboard serves at
// GET /admin/api/lanes. The server builds it from the lane registry (with
// MODELS_ALLOW applied); a nil function keeps the honest empty answer.
func WithLaneCatalog(fn func() LaneCatalog) Option {
	return func(d *Dashboard) {
		d.laneCatalog = fn
	}
}

// APILanes writes the served lane catalog as JSON. Unwired or lane-less both
// answer {"lanes":[]} — the dashboard must never fabricate a lane row.
func (d *Dashboard) APILanes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	cat := LaneCatalog{Lanes: []LaneView{}}
	if d.laneCatalog != nil {
		if v := d.laneCatalog(); v.Lanes != nil {
			cat = v
		}
	}
	_ = json.NewEncoder(w).Encode(cat)
}
