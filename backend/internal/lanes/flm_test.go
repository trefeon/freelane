package lanes

import "testing"

// The builtin table ships the FLM lane; a malformed one must fail here, not
// at the first client request.
func TestFlmRegisteredInBuiltins(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	lane, ok := r.Lane("flm")
	if !ok {
		t.Fatal("builtin registry does not carry the flm lane")
	}
	if lane.BaseURL != "https://flm.stonech.at/v1" {
		t.Errorf("flm base URL = %q, want the measured endpoint", lane.BaseURL)
	}
	if lane.Auth != AuthNone || !lane.DirectOnly {
		t.Errorf("flm lane facts = auth %q direct_only %v, want none/true", lane.Auth, lane.DirectOnly)
	}
	// FLM was probed on the chat wire only (2026-12-26): no upstream
	// responses/messages shape is declared.
	if lane.ResponsesPath != "" || lane.MessagesPath != "" {
		t.Errorf("flm extra paths = responses %q messages %q, want empty", lane.ResponsesPath, lane.MessagesPath)
	}
	for _, m := range lane.Models {
		if len(m.Shapes) != 1 || m.Shapes[0] != ShapeChat {
			t.Errorf("model %q shapes = %v, want [chat] only (the lane answers no other shape)", m.ID, m.Shapes)
		}
	}
}

// The namespaced canonical id and the bare upstream id both resolve.
func TestFlmLaneResolution(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	models := Flm().Models
	if len(models) == 0 {
		t.Fatal("flm declares no models")
	}
	want := models[0]
	for _, id := range []string{Canonical("flm", want.ID), want.ID} {
		lane, model, ok := r.LaneOf(id)
		if !ok || lane.ID != "flm" || model.ID != want.ID {
			t.Fatalf("LaneOf(%q) = (%q, %q, %v), want (flm, %q, true)", id, lane.ID, model.ID, ok, want.ID)
		}
	}
	if _, _, ok := r.LaneOf("flm/definitely-not-a-model"); ok {
		t.Error("LaneOf resolved an id the lane never declared")
	}
}

// Every model that enters the table carries a measured spec lock: a zero
// number would render an honest-looking /v1/models row that lies.
func TestFlmModelsAreSpecLocked(t *testing.T) {
	flm := Flm()
	if len(flm.Models) == 0 {
		t.Fatal("flm declares no models")
	}
	seen := make(map[string]bool, len(flm.Models))
	for _, m := range flm.Models {
		if seen[m.ID] {
			t.Errorf("flm declares model %q twice", m.ID)
		}
		seen[m.ID] = true
		if m.ID != "auto" {
			t.Errorf("flm model id = %q, want the measured auto id", m.ID)
		}
		if m.ContextTokens != 65536 {
			t.Errorf("flm model %q context = %d, want the measured 65536 boundary", m.ID, m.ContextTokens)
		}
		if m.MaxOutputTokens != 8192 {
			t.Errorf("flm model %q output = %d, want the measured 8192 ceiling", m.ID, m.MaxOutputTokens)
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
