package server_test

// Server-level edge tests for malformed chat inputs, relay failure paths,
// healthz/metrics surfaces, and auth scheme edges on the lane-only runtime.
// The pooled subjects this file used to carry (quota annotations, session
// locks, queue healthz fields, country-block memory, model-locked/pin switch
// metrics, quota gauge label escaping) were retired with the pooled side
// (docs/decisions/README.md). Split from server_test.go because
// that file is already 1700+ lines.

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"freelane/backend/internal/testutil"
)

// TestChatOversizedBody413 pins the 32MiB body cap: a larger payload is
// rejected with 413 content_too_large before any lane/upstream contact.
func TestChatOversizedBody413(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	oversized := bytes.Repeat([]byte("a"), 32<<20+1)
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", oversized, nil)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", resp.StatusCode, truncate(string(data), 200))
	}
	if !strings.Contains(string(data), "content_too_large") {
		t.Errorf("body missing content_too_large: %s", truncate(string(data), 200))
	}
	if mock.RequestsSnapshot() != 0 {
		t.Errorf("upstream requests = %d, want 0 (oversized body rejected before any lane contact)", mock.RequestsSnapshot())
	}
}

// TestChatInvalidJSONTable pins the malformed-body matrix: non-object JSON
// (`[]`, `"x"`, garbage, empty body) → 400 invalid_json; a JSON `null` body
// unmarshals to a nil map, which falls through to the missing-model check →
// 400 model_not_found (current behavior pinned).
func TestChatInvalidJSONTable(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	cases := []struct {
		name string
		body string
		want string // error code
	}{
		{"array", `[]`, "invalid_json"},
		{"string", `"x"`, "invalid_json"},
		{"garbage", `{not json`, "invalid_json"},
		{"empty body", ``, "invalid_json"},
		{"null body", `null`, "model_not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(tc.body), nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", resp.StatusCode, data)
			}
			if !strings.Contains(string(data), tc.want) {
				t.Errorf("body missing %q: %s", tc.want, data)
			}
		})
	}
	if mock.RequestsSnapshot() != 0 {
		t.Errorf("upstream requests = %d, want 0 (malformed bodies rejected before any lane contact)", mock.RequestsSnapshot())
	}
}

// TestChatModelAsNumber pins the model type-assertion: a numeric model field
// fails the string assertion and is treated as missing → 400 model_not_found.
func TestChatModelAsNumber(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions",
		[]byte(`{"model":123,"messages":[{"role":"user","content":"hi"}]}`), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "model_not_found") {
		t.Errorf("body missing model_not_found: %s", data)
	}
}

// TestChatStreamStringCoercedFalse pins the stream type assertion: a string
// `"true"` is NOT a bool, so the request is served non-streaming (relayJSON
// accumulates a chat.completion JSON response) instead of SSE.
func TestChatStreamStringCoercedFalse(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-cf", 1, `"choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-cf", 1, `"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]`))
	ts, _ := newTestServer(t, nil, mock)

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
	ts, _ := newTestServer(t, nil, mock)

	req := `{"model":"` + modelA + `","messages":[{"role":"user","content":"hi"}],"stream":false}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(req), nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "upstream_unavailable") {
		t.Errorf("body missing upstream_unavailable: %s", data)
	}
}

// TestRelayStreamMidstreamDeath pins the streaming failure path: an upstream
// scanner error (a line longer than the 16MiB scanner cap) after a delivered
// chunk writes an upstream_stream_error chunk and then [DONE], preserving the
// 200 status — the client sees a clean stream terminator, not a hang.
func TestRelayStreamMidstreamDeath(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatHandler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, testutil.SSEEvent(chunk("chatcmpl-d1", 1, `"choices":[{"index":0,"delta":{"content":"before"},"finish_reason":null}]`)))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// A single line over maxStreamLine (16MiB) makes bufio.Scanner
		// return ErrTooLong mid-stream — a deterministic "connection died
		// mid-response" stand-in.
		_, _ = io.WriteString(w, strings.Repeat("x", 16<<20+1))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody(modelA), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 preserved: %s", resp.StatusCode, truncate(string(data), 200))
	}
	body := string(data)
	if !strings.Contains(body, `"content":"before"`) {
		t.Errorf("stream missing the chunk relayed before the death: %s", truncate(body, 300))
	}
	if !strings.Contains(body, "upstream_stream_error") {
		t.Errorf("stream missing upstream_stream_error chunk: %s", truncate(body, 300))
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Errorf("stream must end with [DONE]: %q", truncate(body, 300))
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return fmt.Sprintf("%s…(%d bytes)", s[:n], len(s))
}

// TestMetricsEmptyLaneTable pins the zero-lane /metrics surface (a valid
// shipped state): a 200 with the gauge families at zero and no per-token
// series (the pooled token/quota gauges died with the retired pooled
// transport, docs/decisions/README.md).
func TestMetricsEmptyLaneTable(t *testing.T) {
	ts, _ := newTestServer(t, nil) // no mocks → no lanes
	resp, data := doJSON(t, http.MethodGet, ts.URL+"/metrics", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200: %s", resp.StatusCode, data)
	}
	body := string(data)
	for _, want := range []string{
		"freelane_proxy_uptime_seconds",
		"freelane_proxy_models_total 0",
		"freelane_proxy_lanes_total 0",
		"freelane_proxy_rate_limit_rejected_total 0",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %s in:\n%s", want, body)
		}
	}
	if strings.Contains(body, `{token="`) {
		t.Errorf("empty lane table emitted a per-token line:\n%s", body)
	}
}

// TestAuthSchemeCaseInsensitive pins the Authorization scheme check: case-insensitive
// "Bearer " / "bearer " / "BEARER " prefix is recognized (RFC 7235 / RFC 6750),
// while an empty value or missing space is rejected with 401.
func TestAuthSchemeCaseInsensitive(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, []string{"sk-test"}, mock)
	chatURL := ts.URL + "/v1/chat/completions"

	for _, hdr := range []map[string]string{
		{"Authorization": "Bearer "}, // empty value
		{"Authorization": "bearer "}, // lowercase empty value
		{"Authorization": "Bearer"},  // no space after scheme
		{"Authorization": "Basic sk-test"},
	} {
		resp, data := doJSON(t, http.MethodPost, chatURL, chatBody(modelA), hdr)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("header %v status = %d, want 401: %s", hdr, resp.StatusCode, data)
		}
	}

	// Case variations of Bearer scheme + value pass.
	for _, hdr := range []map[string]string{
		{"Authorization": "Bearer sk-test"},
		{"Authorization": "bearer sk-test"},
		{"Authorization": "BEARER sk-test"},
		{"Authorization": "bEaReR sk-test"},
	} {
		resp, data := doJSON(t, http.MethodPost, chatURL, chatBody(modelA), hdr)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("scheme %v status = %d, want 200: %s", hdr, resp.StatusCode, data)
		}
	}
}

// TestModelsHEAD pins ServeMux's GET-pattern behavior: a HEAD /v1/models is
// matched by the "GET /v1/models" route and answers 200 with no body.
func TestModelsHEAD(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodHead, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD /v1/models status = %d, want 200: %s", resp.StatusCode, data)
	}
	if len(data) != 0 {
		t.Errorf("HEAD returned a body (%d bytes), want none", len(data))
	}
}
