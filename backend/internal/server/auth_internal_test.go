package server

import (
	"freelane/backend/internal/config"
	"freelane/backend/internal/testutil"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Internal (package server) auth tests: these exercise adminAuth with the
// real constants, so the lockout bound and map cap cannot drift from the
// public behavior the dashboard_test.go rate-limit test depends on.

func TestExtractBearerToken(t *testing.T) {
	tests := []struct {
		input     string
		wantToken string
		wantOK    bool
	}{
		{"Bearer test-tok", "test-tok", true},
		{"bearer test-tok", "test-tok", true},
		{"BEARER test-tok", "test-tok", true},
		{"bEaReR test-tok", "test-tok", true},
		{"  bearer  test-tok  ", "test-tok", true},
		{"Bearer ", "", false},
		{"bearer   ", "", false},
		{"Bearer", "", false},
		{"bearer", "", false},
		{"Basic test-tok", "", false},
		{"", "", false},
		{"x-api-key test-tok", "", false},
	}
	for _, tt := range tests {
		gotToken, gotOK := extractBearerToken(tt.input)
		if gotToken != tt.wantToken || gotOK != tt.wantOK {
			t.Errorf("extractBearerToken(%q) = (%q, %v), want (%q, %v)",
				tt.input, gotToken, gotOK, tt.wantToken, tt.wantOK)
		}
	}
}

// TestNewReqIDUUIDv4 pins the correlation-id mint shape — version nibble 4,
// variant bits 10 — and a fresh value per mint.
func TestNewReqIDUUIDv4(t *testing.T) {
	id := newReqID()
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !re.MatchString(id) {
		t.Errorf("newReqID() = %q, want UUIDv4 shape", id)
	}
	if id2 := newReqID(); id2 == id {
		t.Error("two mints produced the same id")
	}
}

// TestClientRequestIDSanitize pins the X-Request-Id sanitizer (D1): trimmed,
// printable ASCII only, max 64 runes, else dropped ("").
func TestClientRequestIDSanitize(t *testing.T) {
	cases := []struct {
		hdr  string
		want string
	}{
		{"", ""},
		{"abc", "abc"},
		{"  abc  ", "abc"}, // trimmed
		{"a b", "a b"},     // inner spaces kept
		{strings.Repeat("x", 64), strings.Repeat("x", 64)},
		{strings.Repeat("x", 65), ""}, // >64 runes dropped
		{"héllo", ""},                 // non-ASCII dropped
		{"line\nbreak", ""},           // control character dropped
		{"tab\there", ""},             // control character dropped
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if c.hdr != "" {
			r.Header.Set("X-Request-Id", c.hdr)
		}
		if got := clientRequestID(r); got != c.want {
			t.Errorf("clientRequestID(%q) = %q, want %q", c.hdr, got, c.want)
		}
	}
}

// TestAdminReloadAdminSensitiveGate pins the auth boundary on POST
// /admin/reload: reload is a state-changing admin action (re-reads .env +
// JSON, atomically swaps config, resets the rate limiter), so with
// ADMIN_TOKEN unset it must require a loopback client (adminSensitive),
// mirroring the /admin/config wiring. With ADMIN_TOKEN set the bearer-token
// gate still applies and keeps working from non-loopback clients.
func TestAdminReloadAdminSensitiveGate(t *testing.T) {
	// Isolate cwd: handleReload runs config.Load("") which reads ./.env
	// (see TestAdminReload).
	t.Chdir(testutil.TempDir(t))

	reload := func(t *testing.T, srv *Server, remote, host, auth string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/admin/reload", nil)
		req.RemoteAddr = remote
		req.Host = host
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}

	t.Run("open mode non-loopback forbidden", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		srv := newServerOpts(t, mock, nil) // no ADMIN_TOKEN, no API keys
		if got := reload(t, srv, "198.51.100.7:1234", "proxy.example.com", ""); got != http.StatusForbidden {
			t.Errorf("reload from non-loopback client without ADMIN_TOKEN = %d, want 403", got)
		}
	})

	t.Run("open mode loopback allowed", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		srv := newServerOpts(t, mock, nil)
		if got := reload(t, srv, "127.0.0.1:1234", "127.0.0.1:3457", ""); got != http.StatusOK {
			t.Errorf("reload from loopback client = %d, want 200", got)
		}
	})

	t.Run("admin token bearer gate", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		srv := newServerOpts(t, mock, func(c *config.Config) { c.AdminToken = "admin-secret" })
		if got := reload(t, srv, "198.51.100.7:1234", "proxy.example.com", ""); got != http.StatusUnauthorized {
			t.Errorf("reload without bearer = %d, want 401", got)
		}
		if got := reload(t, srv, "198.51.100.7:1234", "proxy.example.com", "admin-secret"); got != http.StatusOK {
			t.Errorf("reload with bearer = %d, want 200", got)
		}
	})

	t.Run("factory default token remote forbidden", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		srv := newServerOpts(t, mock, func(c *config.Config) { c.AdminToken = config.DefaultAdminToken })
		if got := reload(t, srv, "198.51.100.7:1234", "proxy.example.com", config.DefaultAdminToken); got != http.StatusForbidden {
			t.Errorf("reload from non-loopback under factory-default token = %d, want 403 (publicly-known password is anonymous-equivalent)", got)
		}
	})

	t.Run("factory default token loopback allowed", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		srv := newServerOpts(t, mock, func(c *config.Config) { c.AdminToken = config.DefaultAdminToken })
		if got := reload(t, srv, "127.0.0.1:1234", "127.0.0.1:3457", config.DefaultAdminToken); got != http.StatusOK {
			t.Errorf("reload from loopback under factory-default token = %d, want 200", got)
		}
	})

	t.Run("admin bearer works even with API_KEYS configured", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		srv := newServerOpts(t, mock, func(c *config.Config) {
			c.AdminToken = "admin-secret"
			c.APIKeys = []string{"sk-client"}
		})
		// DASH-AUTH-001 regression: the old chain stacked requireAuth above
		// adminSensitive, demanding the admin bearer ALSO be a client API
		// key — no single credential satisfied both and the documented
		// ADMIN_TOKEN-only workflow 401'd.
		if got := reload(t, srv, "198.51.100.7:1234", "proxy.example.com", "admin-secret"); got != http.StatusOK {
			t.Errorf("reload with admin bearer while API_KEYS set = %d, want 200", got)
		}
	})
}
