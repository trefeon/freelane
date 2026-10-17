package gateway_test

// Ported from backend/internal/server/server_edge_test.go (M0 slice 7).

// HTTP-level edge tests for the non-streaming chat leg: the handler's
// stream coercion (a string stream value is not a bool, so the request is
// served by relayJSON) and the relayJSON failure path (a garbage upstream
// line surfaces as one 502 upstream_unavailable, nothing partial). Harness
// delta: the legacy nil apiKeys argument is gone — the app server takes no
// key list yet.

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"freelane/app/internal/testutil"
)

// TestChatStreamStringCoercedFalse pins the stream type assertion: a string
// `"true"` is NOT a bool, so the request is served non-streaming (relayJSON
// accumulates a chat.completion JSON response) instead of SSE.
func TestChatStreamStringCoercedFalse(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-cf", 1, `"choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-cf", 1, `"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]`))
	ts, _ := newTestServer(t, mock)

	req := `{"model":"` + modelA + `","messages":[{"role":"user","content":"hi"}],"stream":"true"}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(req), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json (string stream coerced to non-stream)", ct)
	}
	if strings.Contains(string(data), "data: ") {
		t.Errorf("response is SSE despite string stream value: %s", truncate(string(data), 200))
	}
	if !strings.Contains(string(data), "Hello") {
		t.Errorf("accumulated JSON missing content: %s", truncate(string(data), 200))
	}
}

// TestRelayJSONGarbageUpstream502 pins the non-streaming failure path: an
// upstream line that looks like JSON but fails to decode errors the
// accumulator → 502 upstream_unavailable (nothing partial is written).
func TestRelayJSONGarbageUpstream502(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatHandler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// A '{'-prefixed line that is not valid JSON: parseSSEData accepts
		// it as a payload, the accumulator's decode fails.
		_, _ = io.WriteString(w, `{"choices":[`)
	}
	ts, _ := newTestServer(t, mock)

	req := `{"model":"` + modelA + `","messages":[{"role":"user","content":"hi"}],"stream":false}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(req), nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "upstream_unavailable") {
		t.Errorf("body missing upstream_unavailable: %s", data)
	}
}
