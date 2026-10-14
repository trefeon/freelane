// Package testmock serves a simulated keyless lane for lanewire tests. The
// simulation lives outside the production transport — the client branches on
// nothing and the mock reaches into nothing — mirroring
// backend/internal/upstream/testmock, which keeps the codebuff simulation out
// of the wire client.
//
// The mock exists to pin the two things a mocked lane can actually prove:
// the header assembly (notably the ABSENT Authorization) and the refusal
// classification. It proves nothing about an upstream's capability; only a
// live probe does that.
package testmock

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
)

// Recorded is one request the mock lane received. Authorization is recorded
// verbatim — the empty string is the assertion a keyless transport makes.
type Recorded struct {
	Path          string
	Method        string
	Authorization string
	Accept        string
	UserAgent     string
	Body          string
}

// Response is the scripted answer for one path. Status 0 means 200.
type Response struct {
	Status int
	Header map[string]string
	Body   string
}

// Server is a mock keyless lane.
type Server struct {
	// Responses maps a request path to its scripted answer. A path with no
	// entry answers 404 with a model-not-found body.
	Responses map[string]Response

	mu       sync.Mutex
	requests []Recorded
	srv      *httptest.Server
}

// New starts a mock lane on a loopback listener. Callers must Close it.
func New() *Server {
	m := &Server{Responses: map[string]Response{}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	return m
}

// URL is the mock lane's base URL.
func (s *Server) URL() string { return s.srv.URL }

// Close shuts the mock lane down.
func (s *Server) Close() { s.srv.Close() }

// Requests returns every request the mock lane saw, in order.
func (s *Server) Requests() []Recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Recorded(nil), s.requests...)
}

// ScriptChatStream scripts a 200 streaming answer for path: the raw SSE text.
func (s *Server) ScriptChatStream(path string, frames string) {
	s.script(path, Response{Status: http.StatusOK, Header: map[string]string{"Content-Type": "text/event-stream"}, Body: frames})
}

// ScriptChatJSON scripts a 200 non-streaming answer for path.
func (s *Server) ScriptChatJSON(path string, body string) {
	s.script(path, Response{Status: http.StatusOK, Header: map[string]string{"Content-Type": "application/json"}, Body: body})
}

// ScriptRefusal scripts a refusal for path with an explicit status and body —
// the shape a real lane returns its quota wall, region block or model verdict
// in.
func (s *Server) ScriptRefusal(path string, status int, header map[string]string, body string) {
	s.script(path, Response{Status: status, Header: header, Body: body})
}

// ScriptModels answers a lane catalog probe.
func (s *Server) ScriptModels(path string, ids []string) {
	rows := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, map[string]any{"id": id})
	}
	body, _ := json.Marshal(map[string]any{"object": "list", "data": rows})
	s.ScriptChatJSON(path, string(body))
}

func (s *Server) script(path string, r Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Responses[path] = r
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, Recorded{
		Path:          r.URL.Path,
		Method:        r.Method,
		Authorization: r.Header.Get("Authorization"),
		Accept:        r.Header.Get("Accept"),
		UserAgent:     r.Header.Get("User-Agent"),
		Body:          string(body),
	})
	resp, ok := s.Responses[r.URL.Path]
	s.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"model_not_found"}}`)
		return
	}
	for k, v := range resp.Header {
		w.Header().Set(k, v)
	}
	status := resp.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, resp.Body)
}
