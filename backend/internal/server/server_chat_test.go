package server_test

// The pooled chat-path tests this file used to pin are retired with the
// vendor (docs/decisions/freebuff-removal.md): the waiting room, session
// admission and its 409s (session_superseded, model_ip_limited), bans,
// per-model rate-limit memory, the capacity-deferred retry budget, run
// accounting, and the free-mode refusal taxonomy all died with the pooled
// Freebuff transport. Lane routing and the lane refusal mapping are pinned
// in lane_test.go; what stays here is the OpenAI-surface request/relay
// shape the lane runtime still owns.

import (
	"encoding/json"
	"net/http"
	"testing"

	"freelane/backend/internal/testutil"
)

// TestOpenAIChatStampsSystemCacheMarker pins the live-captured CLI 0.1.2
// shape (2026-09-28): the chat POST carries cache_control ephemeral on the
// system message object. Anthropic-ingress conformance tests still pin a
// marker-free body on their path — this is the OpenAI-family surface only.
func TestOpenAIChatStampsSystemCacheMarker(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	body := []byte(`{"model":"` + modelA + `","messages":[{"role":"system","content":"You are a helper."},{"role":"user","content":"hi"}],"stream":false}`)
	resp, _ := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", body, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if !mock.BodyContains(`"cache_control":{"type":"ephemeral"}`) {
		t.Error("upstream chat body missing system cache_control ephemeral marker")
	}
}

func TestMethodNotAllowed(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, _ := doJSON(t, http.MethodGet, ts.URL+"/v1/chat/completions", nil, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET chat status = %d, want 405", resp.StatusCode)
	}

	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST models status = %d, want 405", resp.StatusCode)
	}

	resp, _ = doJSON(t, http.MethodGet, ts.URL+"/v1/nope", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown path status = %d, want 404", resp.StatusCode)
	}
}

func TestChatReasoningEffort(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()

	ts, _ := newTestServer(t, nil, mock)

	bodyBytes, _ := json.Marshal(map[string]any{
		"model":     modelA,
		"messages":  []any{map[string]any{"role": "user", "content": "hi"}},
		"reasoning": map[string]any{"effort": "max"},
		"stream":    true,
	})

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", bodyBytes, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}

	if len(mock.RecordedChatBodies) == 0 {
		t.Fatal("no chat requests recorded upstream")
	}
	var upstreamPayload map[string]any
	if err := json.Unmarshal([]byte(mock.RecordedChatBodies[len(mock.RecordedChatBodies)-1]), &upstreamPayload); err != nil {
		t.Fatalf("unmarshal upstream body: %v: %s", err, data)
	}
	if gotEffort := upstreamPayload["reasoning_effort"]; gotEffort != "max" {
		t.Errorf("upstream reasoning_effort = %v, want \"max\"", gotEffort)
	}
}
