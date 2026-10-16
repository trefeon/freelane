package lanes

import "testing"

// The builtin table ships both lanes; a malformed one must fail here, not at
// the first client request.
func TestOvhRegisteredInBuiltins(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	lane, ok := r.Lane("ovh")
	if !ok {
		t.Fatal("builtin registry does not carry the ovh lane")
	}
	if lane.BaseURL != "https://oai.endpoints.kepler.ai.cloud.ovh.net/v1" {
		t.Errorf("ovh base URL = %q, want the measured endpoint", lane.BaseURL)
	}
	if lane.Auth != AuthNone || !lane.DirectOnly {
		t.Errorf("ovh lane facts = auth %q direct_only %v, want none/true", lane.Auth, lane.DirectOnly)
	}
	// OVH answers /responses with 422 for every id (measured 2026-10-16): the
	// lane is chat-only, and the empty ResponsesPath is the fact that says so.
	if lane.ResponsesPath != "" {
		t.Errorf("ovh responses path = %q, want empty (upstream answers 422)", lane.ResponsesPath)
	}
	for _, m := range lane.Models {
		if len(m.Shapes) != 1 || m.Shapes[0] != ShapeChat {
			t.Errorf("model %q shapes = %v, want [chat] only (the lane answers no other shape)", m.ID, m.Shapes)
		}
	}
}

// The namespaced canonical id and the bare upstream id both resolve; a bare
// id is legal exactly because Register refuses to let two lanes own one.
func TestOvhLaneResolution(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	models := Ovh().Models
	if len(models) == 0 {
		t.Fatal("ovh declares no models")
	}
	want := models[0]
	for _, id := range []string{Canonical("ovh", want.ID), want.ID} {
		lane, model, ok := r.LaneOf(id)
		if !ok || lane.ID != "ovh" || model.ID != want.ID {
			t.Fatalf("LaneOf(%q) = (%q, %q, %v), want (ovh, %q, true)", id, lane.ID, model.ID, ok, want.ID)
		}
	}
	if _, _, ok := r.LaneOf("ovh/definitely-not-a-model"); ok {
		t.Error("LaneOf resolved an id the lane never declared")
	}
}

// Every model that enters the table carries a measured spec lock: a zero
// number would render an honest-looking /v1/models row that lies, and a
// duplicate id would render two rows for one wire id.
func TestOvhModelsAreSpecLocked(t *testing.T) {
	ovh := Ovh()
	if len(ovh.Models) == 0 {
		t.Fatal("ovh declares no models")
	}
	seen := make(map[string]bool, len(ovh.Models))
	for _, m := range ovh.Models {
		if seen[m.ID] {
			t.Errorf("ovh declares model %q twice", m.ID)
		}
		seen[m.ID] = true
		if m.ContextTokens <= 0 || m.MaxOutputTokens <= 0 {
			t.Errorf("model %q spec lock = ctx %d out %d, want measured positive numbers", m.ID, m.ContextTokens, m.MaxOutputTokens)
		}
		if len(m.Shapes) == 0 {
			t.Errorf("model %q declares no wire shape", m.ID)
		}
		if !m.Streaming {
			t.Errorf("model %q is in the table without a verified SSE stream", m.ID)
		}
		if !m.Tools {
			t.Errorf("model %q is in the table without a verified tool call", m.ID)
		}
	}
}
