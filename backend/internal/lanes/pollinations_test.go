package lanes

import "testing"

// The builtin table ships the Pollinations Classic lane; a malformed one must
// fail here, not at the first client request.
func TestPollinationsRegisteredInBuiltins(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	lane, ok := r.Lane("pollinations")
	if !ok {
		t.Fatal("builtin registry does not carry the pollinations lane")
	}
	if lane.BaseURL != "https://text.pollinations.ai/v1" {
		t.Errorf("pollinations base URL = %q, want the measured endpoint", lane.BaseURL)
	}
	if lane.Auth != AuthNone || !lane.DirectOnly {
		t.Errorf("pollinations lane facts = auth %q direct_only %v, want none/true", lane.Auth, lane.DirectOnly)
	}
	// Pollinations Classic was probed on the chat wire only (2026-12-26): no
	// upstream responses/messages shape is declared.
	if lane.ResponsesPath != "" || lane.MessagesPath != "" {
		t.Errorf("pollinations extra paths = responses %q messages %q, want empty", lane.ResponsesPath, lane.MessagesPath)
	}
	for _, m := range lane.Models {
		if len(m.Shapes) != 1 || m.Shapes[0] != ShapeChat {
			t.Errorf("model %q shapes = %v, want [chat] only", m.ID, m.Shapes)
		}
	}
}

// The namespaced canonical id and the bare upstream id both resolve.
func TestPollinationsLaneResolution(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins() = %v", err)
	}
	models := Pollinations().Models
	if len(models) == 0 {
		t.Fatal("pollinations declares no models")
	}
	want := models[0]
	for _, id := range []string{Canonical("pollinations", want.ID), want.ID} {
		lane, model, ok := r.LaneOf(id)
		if !ok || lane.ID != "pollinations" || model.ID != want.ID {
			t.Fatalf("LaneOf(%q) = (%q, %q, %v), want (pollinations, %q, true)", id, lane.ID, model.ID, ok, want.ID)
		}
	}
	if _, _, ok := r.LaneOf("pollinations/definitely-not-a-model"); ok {
		t.Error("LaneOf resolved an id the lane never declared")
	}
}

// Every model that enters the table carries a measured spec lock.
func TestPollinationsModelsAreSpecLocked(t *testing.T) {
	poll := Pollinations()
	if len(poll.Models) == 0 {
		t.Fatal("pollinations declares no models")
	}
	seen := make(map[string]bool, len(poll.Models))
	for _, m := range poll.Models {
		if seen[m.ID] {
			t.Errorf("pollinations declares model %q twice", m.ID)
		}
		seen[m.ID] = true
		if m.ID != "openai-fast" {
			t.Errorf("pollinations model id = %q, want the measured openai-fast id", m.ID)
		}
		if m.ContextTokens != 2402 {
			t.Errorf("pollinations model %q context = %d, want the measured 2402-token recall", m.ID, m.ContextTokens)
		}
		if m.MaxOutputTokens != 1500 {
			t.Errorf("pollinations model %q output = %d, want the measured 1500 ceiling", m.ID, m.MaxOutputTokens)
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
