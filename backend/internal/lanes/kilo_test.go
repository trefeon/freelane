package lanes

import "testing"

// Builtins is what the gateway boots with: a malformed table must fail here,
// not at the first client request.
func TestBuiltinsRegisterCleanly(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	if r.Len() == 0 {
		t.Fatal("builtin registry carries no lane")
	}
	lane, ok := r.Lane("kilo")
	if !ok {
		t.Fatal("builtin registry does not carry the kilo lane")
	}
	if lane.BaseURL != "https://ai-gateway.kilo.ai/api/v1" {
		t.Errorf("kilo base URL = %q, want the measured endpoint", lane.BaseURL)
	}
	if lane.Auth != AuthNone || !lane.DirectOnly {
		t.Errorf("kilo lane facts = auth %q direct_only %v, want none/true", lane.Auth, lane.DirectOnly)
	}
}

// The namespaced canonical id and the bare upstream id both resolve; a bare
// id is legal exactly because Register refuses to let two lanes own one.
func TestKiloLaneResolution(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	models := Kilo().Models
	if len(models) == 0 {
		t.Fatal("kilo declares no models")
	}
	want := models[0]
	for _, id := range []string{Canonical("kilo", want.ID), want.ID} {
		lane, model, ok := r.LaneOf(id)
		if !ok || lane.ID != "kilo" || model.ID != want.ID {
			t.Fatalf("LaneOf(%q) = (%q, %q, %v), want (kilo, %q, true)", id, lane.ID, model.ID, ok, want.ID)
		}
	}
	if _, _, ok := r.LaneOf("kilo/definitely-not-a-model"); ok {
		t.Error("LaneOf resolved an id the lane never declared")
	}
}

// Every model that enters the table carries a measured spec lock: a zero
// number would render an honest-looking /v1/models row that lies, and a
// duplicate id would render two rows for one wire id.
func TestKiloModelsAreSpecLocked(t *testing.T) {
	kilo := Kilo()
	if len(kilo.Models) == 0 {
		t.Fatal("kilo declares no models")
	}
	seen := make(map[string]bool, len(kilo.Models))
	for _, m := range kilo.Models {
		if seen[m.ID] {
			t.Errorf("kilo declares model %q twice", m.ID)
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
	}
}
