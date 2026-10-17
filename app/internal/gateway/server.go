package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"freelane/app/internal/convert"
)

// Server relays the OpenAI chat surface onto the lane registry. M0 is a
// reverse-proxy shape and nothing more: no auth, no quota, no canon
// substitution — the request leg runs convert's normalize pipeline
// (whitelist/null-drop, schema normalization, tool-name legalization).
type Server struct {
	reg *Registry
	// client has no timeout: a streamed upstream answer may legitimately stay
	// open past any fixed budget, and the request context carries the
	// client's own cancellation.
	client *http.Client
	// logger carries the relay's structured lines (stream write failures,
	// mid-stream upstream deaths). NewServer wires slog.Default(); the
	// operator-facing handler wiring lands with the config slice.
	logger *slog.Logger
}

// NewServer returns a server over reg (which may be nil: every lookup then
// misses). Registry construction keeps the plain New name it shares with the
// old lanes package this table was ported from.
func NewServer(reg *Registry) *Server {
	return &Server{reg: reg, client: &http.Client{}, logger: slog.Default()}
}

// Handler returns the HTTP surface.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("/v1/chat/completions", s.handleChat)
	return mux
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	// The raw map feeds only the model/stream reads below: the body the
	// upstream actually sees is the normalized request built further down
	// (whitelist/null-drop, developer->system, tool-schema normalization
	// and tool-name legalization) — the conformance suites assert that
	// upstream body.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	var sentModel string
	if raw, ok := doc["model"]; ok {
		_ = json.Unmarshal(raw, &sentModel)
	}
	if strings.TrimSpace(sentModel) == "" {
		writeError(w, http.StatusBadRequest, "model is required")
		return
	}
	var stream bool
	if raw, ok := doc["stream"]; ok {
		_ = json.Unmarshal(raw, &stream)
	}

	lane, def, ok := s.reg.ResolveModel(sentModel)
	if !ok {
		writeError(w, http.StatusNotFound, "model "+sentModel+" is not served by any lane")
		return
	}
	// Build the wire body: NormalizeRequestMappedOpts runs the convert
	// request pipeline (whitelist/null-drop, developer->system, tool-schema
	// normalization, reasoning extraction) and legalizes wire-illegal/
	// duplicate tool names, returning the mapper the response legs use to
	// restore the client's own names. The legacy system cache-marker stamp
	// (stampOpenAISystemCacheMarker, backend/internal/server/openai.go:116)
	// lands with the cache-marker slice.
	normalized, toolMap, err := convert.NormalizeRequestMappedOpts(body, def.ID, convert.DefaultOptions())
	if err != nil {
		writeError(w, http.StatusBadRequest, "request body must be a valid JSON object: "+err.Error())
		return
	}
	// The upstream is always asked to stream: both legs relay an upstream
	// SSE stream (relayStream forwards its frames, relayJSON accumulates
	// the single answer), so a JSON upstream shape could not be relayed.
	// Mirrors the legacy lane transport's forceStreaming rewrite (lane.go),
	// folded into the handler for now; the old doc["model"] rewrite is
	// dropped — normalize's modelOverride already stamped def.ID.
	var wireDoc map[string]json.RawMessage
	if err := json.Unmarshal(normalized, &wireDoc); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode upstream body")
		return
	}
	wireDoc["stream"] = json.RawMessage("true")
	out, err := json.Marshal(wireDoc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode upstream body")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		strings.TrimRight(lane.BaseURL, "/")+lane.ChatPath, bytes.NewReader(out))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to build upstream request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	// The upstream is always asked for an SSE stream: both legs relay one
	// (relayStream forwards frames, relayJSON accumulates the answer). No
	// Authorization header is ever sent: M0 lanes are keyless.
	req.Header.Set("Accept", "text/event-stream")

	resp, err := s.client.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream request failed: "+err.Error())
		return
	}
	defer func() { _ = resp.Body.Close() }()

	// Only a 200 upstream enters a relay: relayStream opens the response
	// itself with WriteHeader(200) + text/event-stream and relayJSON with a
	// 200 JSON document, so an upstream error body must pass through with
	// its own status instead of being spoken inside a 200 response (the
	// translated error envelopes land with the error-taxonomy slice).
	if resp.StatusCode == http.StatusOK {
		stats := &relayStats{servedModel: def.ID, requestedModel: sentModel, toolMap: toolMap}
		if stream {
			s.relayStream(r.Context(), w, resp.Body, stats, time.Now())
		} else {
			s.relayJSON(r.Context(), w, resp.Body, stats, time.Now())
		}
		return
	}

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if stream {
		// Reverse-proxy shape: never buffer the whole body, never let an
		// intermediary buffer it either.
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		return
	}
}

// writeError renders the OpenAI-shaped error envelope the chat surface uses.
func writeError(w http.ResponseWriter, status int, msg string) {
	payload, err := json.Marshal(map[string]any{
		"error": map[string]string{"message": msg, "type": "invalid_request_error"},
	})
	if err != nil {
		payload = []byte(`{"error":{"message":"internal error","type":"invalid_request_error"}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}
