package lanes

import "testing"

// The builtin table ships the APIsFreeLLM lane; a malformed one must fail
// here, not at the first client request.
func TestApiAiFreeRegisteredInBuiltins(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	lane, ok := r.Lane("apiaifree")
	if !ok {
		t.Fatal("builtin registry does not carry the apiaifree lane")
	}
	if lane.BaseURL != "https://api.apiaifree.com/v1" {
		t.Errorf("apiaifree base URL = %q, want the measured endpoint", lane.BaseURL)
	}
	if lane.Auth != AuthNone || !lane.DirectOnly {
		t.Errorf("apiaifree lane facts = auth %q direct_only %v, want none/true", lane.Auth, lane.DirectOnly)
	}
	// APIsFreeLLM was probed on the chat wire only (2026-12-26): no upstream
	// responses/messages shape is declared.
	if lane.ResponsesPath != "" || lane.MessagesPath != "" {
		t.Errorf("apiaifree extra paths = responses %q messages %q, want empty", lane.ResponsesPath, lane.MessagesPath)
	}
	for _, m := range lane.Models {
		if len(m.Shapes) != 1 || m.Shapes[0] != ShapeChat {
			t.Errorf("model %q shapes = %v, want [chat] only (the lane answers no other shape)", m.ID, m.Shapes)
		}
	}
}

// The namespaced canonical id and the bare upstream id both resolve.
func TestApiAiFreeLaneResolution(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	models := ApiAiFree().Models
	if len(models) == 0 {
		t.Fatal("apiaifree declares no models")
	}
	want := models[0]
	for _, id := range []string{Canonical("apiaifree", want.ID), want.ID} {
		lane, model, ok := r.LaneOf(id)
		if !ok || lane.ID != "apiaifree" || model.ID != want.ID {
			t.Fatalf("LaneOf(%q) = (%q, %q, %v), want (apiaifree, %q, true)", id, lane.ID, model.ID, ok, want.ID)
		}
	}
	if _, _, ok := r.LaneOf("apiaifree/definitely-not-a-model"); ok {
		t.Error("LaneOf resolved an id the lane never declared")
	}
}

// Every model that enters the table carries a measured spec lock: a zero
// number would render an honest-looking /v1/models row that lies.
func TestApiAiFreeModelsAreSpecLocked(t *testing.T) {
	api := ApiAiFree()
	if len(api.Models) == 0 {
		t.Fatal("apiaifree declares no models")
	}
	seen := make(map[string]bool, len(api.Models))
	for _, m := range api.Models {
		if seen[m.ID] {
			t.Errorf("apiaifree declares model %q twice", m.ID)
		}
		seen[m.ID] = true
		if m.ID != "free-ai" {
			t.Errorf("apiaifree model id = %q, want the measured free-ai id", m.ID)
		}
		if m.ContextTokens != 31648 {
			t.Errorf("apiaifree model %q context = %d, want the measured 31648 recall", m.ID, m.ContextTokens)
		}
		if m.MaxOutputTokens != 16000 {
			t.Errorf("apiaifree model %q output = %d, want the measured 16000 ceiling", m.ID, m.MaxOutputTokens)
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
