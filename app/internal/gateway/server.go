package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Server relays the OpenAI chat surface onto the lane registry. M0 is a
// reverse-proxy shape and nothing more: no auth, no quota, no convert
// pipeline, no canon substitution.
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
	// A raw-message map keeps every nested value (the messages, the tool
	// schemas) byte-identical on the wire; only the model field is rewritten.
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
	doc["model"], _ = json.Marshal(def.ID)
	out, err := json.Marshal(doc)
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
	// The Accept header states the client's stream intent so an upstream can
	// answer in the shape the client asked for. No Authorization header is
	// ever sent: M0 lanes are keyless.
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}

	resp, err := s.client.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream request failed: "+err.Error())
		return
	}
	defer func() { _ = resp.Body.Close() }()

	// Only a 200 upstream enters the relay: relayStream opens the response
	// itself with WriteHeader(200) + text/event-stream, so an upstream error
	// body must pass through with its own status instead of being spoken
	// inside a 200 SSE frame (the translated error envelopes land with the
	// error-taxonomy slice).
	if stream && resp.StatusCode == http.StatusOK {
		stats := &relayStats{servedModel: def.ID, requestedModel: sentModel}
		s.relayStream(r.Context(), w, resp.Body, stats, time.Now())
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
	// M0 slice 6: the non-streaming leg stays a raw passthrough — relayJSON
	// (the accumulator drain, model stamping and finish-reason alignment)
	// lands with the accumulator slice.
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
