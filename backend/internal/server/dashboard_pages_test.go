package server

import (
	"freelane/backend/internal/config"
	"freelane/backend/internal/testutil"
	"freelane/backend/internal/updatecheck"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// --- Open Dashboard Auth Optional -------------------------------------------

// TestDashboardAuthOptional verifies open-mode dashboard access when
// ADMIN_TOKEN is unset: loopback clients are served, remote clients are
// refused with 403 by the open-mode gate in dashboardAuth (setting
// ADMIN_TOKEN restores remote access).
func TestDashboardAuthOptional(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	srv := newServer(t, mock, nil)
	for _, host := range []string{"127.0.0.1:3457", "localhost:3457"} {
		req := httptest.NewRequest(http.MethodGet, "/admin", nil)
		req.RemoteAddr = "127.0.0.1:5555"
		req.Host = host
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("loopback host %s: status = %d, want 200", host, rec.Code)
		}
	}
	// Open mode is loopback-only: a remote peer is refused, since the
	// dashboard read tier must not be anonymously readable from off-box.
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	req.Host = "192.168.1.50:3457"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("remote host 192.168.1.50:3457: status = %d, want 403", rec.Code)
	}
}

// TestDashboardBannerHiddenWithAdminToken verifies the banner never shows
// when ADMIN_TOKEN is set.
func TestDashboardBannerHiddenWithAdminToken(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	srv := newServerCfg(t, mock, func(c *config.Config) { c.AdminToken = "secret" })
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Host = "192.168.1.50:3457"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	// Without the cookie the request redirects to login (still no banner on
	// the login page).
	if strings.Contains(rec.Body.String(), "Dashboard is open") {
		t.Error("banner shown with ADMIN_TOKEN set")
	}
}

// --- #45: playground ---------------------------------------------------------

func TestPlaygroundPageRenders(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	srv := newServer(t, mock, nil)
	req := httptest.NewRequest(http.MethodGet, "/admin/playground", nil)
	// Loopback peer + host: the open-mode dashboard gate requires both.
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	page := rec.Body.String()
	if !strings.Contains(page, "freelane") && !strings.Contains(page, "admin") {
		t.Error("playground page missing SPA content")
	}
}

// TestPlaygroundChatStreams verifies the playground chat endpoint streams
// the real chat pipeline (SSE body) without an API key.
func TestPlaygroundChatStreams(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	srv := newServer(t, mock, nil)
	body := `{"model":"deepseek/deepseek-v4-flash","prompt":"ping","stream":true}`
	req := httptest.NewRequest(http.MethodPost, "/admin/playground/chat", strings.NewReader(body))
	req.Host = "127.0.0.1:3457"
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Errorf("content-type = %q, want text/event-stream", ct)
	}
	if !strings.Contains(rec.Body.String(), "data:") {
		t.Error("no SSE data in playground response")
	}
}

// --- #50b: update badge ------------------------------------------------------

func TestUpdateBadgeRendered(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	var hits atomic.Int64
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
	}))
	defer gh.Close()
	tr := &rewriteTransport{target: gh.URL}
	checker := updatecheck.New(updatecheck.DefaultRepo, &http.Client{Transport: tr})
	srv := newServerCfg(t, mock, nil, func(s *Server) {
		s.version = "v0.9.3"
		s.updates = checker
	})
	req := httptest.NewRequest(http.MethodGet, "/admin/api/version", nil)
	// Loopback peer: the open-mode dashboard gate requires a loopback
	// RemoteAddr in addition to the loopback Host.
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()
	t.Logf("hits=%d body=%s", hits.Load(), body)
	if !strings.Contains(body, `"has_update":true`) {
		t.Errorf("version api missing has_update:true in: %s", body)
	}
	if !strings.Contains(body, `"latest_version":"v9.9.9"`) {
		t.Errorf("version api missing latest_version v9.9.9 in: %s", body)
	}
	if hits.Load() == 0 {
		t.Error("update checker never queried")
	}
}

// rewriteTransport sends every request to target (tests must not contact
// api.github.com).
type rewriteTransport struct {
	target string
}

func (t *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = "http"
	clone.URL.Host = strings.TrimPrefix(t.target, "http://")
	return http.DefaultTransport.RoundTrip(clone)
}

// newServer builds a test server over one mock lane with a config mutation
// and optional server options; returns the raw *Server for registry/option
// assertions.
func newServer(t *testing.T, mock *testutil.MockLane, mut func(*config.Config)) *Server {
	t.Helper()
	return newServerOpts(t, mock, mut)
}

func newServerCfg(t *testing.T, mock *testutil.MockLane, mut func(*config.Config), opts ...func(*Server)) *Server {
	t.Helper()
	return newServerOpts(t, mock, mut, opts...)
}

func newServerOpts(t *testing.T, mock *testutil.MockLane, mut func(*config.Config), opts ...func(*Server)) *Server {
	t.Helper()
	srv, _ := newTestServerStack(t, nil, []*testutil.MockLane{mock}, mut, nil, nil, opts...)
	return srv
}
