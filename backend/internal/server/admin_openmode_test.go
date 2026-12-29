package server

import (
	"freelane/backend/internal/config"
	"freelane/backend/internal/testutil"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// newReviewFixServer builds a full server over a fresh temp working
// directory seeded with the given .env content, mirroring the external
// newTestServerCfg wiring so these regression tests exercise the real
// lane/dashboard stack.
func newReviewFixServer(t *testing.T, envContent string, mut func(*config.Config)) *Server {
	t.Helper()
	t.Chdir(testutil.TempDir(t))
	if err := os.WriteFile(".env", []byte(envContent), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	mock := testutil.NewLane()
	t.Cleanup(mock.Close)
	srv, _ := newTestServerStack(t, nil, []*testutil.MockLane{mock}, func(c *config.Config) {
		*c = cfg
		if mut != nil {
			mut(c)
		}
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	return srv
}

// TestAdminDashboardOpenModeRemote403 pins the open-mode dashboard gate:
// with ADMIN_TOKEN unset a non-loopback client gets 403 on the
// AuthDashboard read tier instead of anonymous access, loopback is still
// served, the AuthNone routes (login page) stay reachable remotely, and
// setting ADMIN_TOKEN restores the previous remote behavior.
func TestAdminDashboardOpenModeRemote403(t *testing.T) {
	s := newReviewFixServer(t, "", func(c *config.Config) { c.AdminToken = "" })
	h := s.Handler()

	remoteReq := func(path string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "203.0.113.5:4444" // TEST-NET-3: never a loopback peer
		req.Host = "dashboard.example.com"
		return req
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, remoteReq("/admin/api/overview"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("open-mode remote /admin/api/overview status = %d, want 403", rec.Code)
	}

	loopReq := httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	loopReq.RemoteAddr = "127.0.0.1:5111"
	loopReq.Host = "127.0.0.1:3457"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, loopReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("open-mode loopback /admin/api/overview status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// AuthNone: the login page stays reachable remotely (open-mode GET
	// redirects to /admin rather than 403).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, remoteReq("/admin/login"))
	if rec.Code != http.StatusFound {
		t.Fatalf("open-mode remote /admin/login status = %d, want 302", rec.Code)
	}

	// Setting ADMIN_TOKEN restores the current remote behavior: an
	// unauthenticated remote request is redirected to login, not 403'd.
	secured := newReviewFixServer(t, "ADMIN_TOKEN=secret123\n", nil)
	rec = httptest.NewRecorder()
	secured.Handler().ServeHTTP(rec, remoteReq("/admin/api/overview"))
	if rec.Code != http.StatusFound {
		t.Fatalf("token-mode remote /admin/api/overview status = %d, want 302", rec.Code)
	}
}

// TestAdminSmokeOversizedFormBodyCapped is retired with the pooled smoke
// endpoint: /admin/smoke probed a pooled token and died with the pooled side.

// TestAdminChangePasswordApplierPropagatesRateLimit pins the sync-applier
// seam (unified-store): every mutation swaps mem through applyReloadedConfig,
// which must push the derived config into the live rate limiter too —
// historically the change-password reload skipped SetRate. The knob arrives
// via the settings overlay (no file read on the mutation path); an
// out-of-band .env edit stays invisible to mutations (boot seed only, I4).
func TestAdminChangePasswordApplierPropagatesRateLimit(t *testing.T) {
	s := newReviewFixServer(t, "ADMIN_TOKEN=secret123\nRATE_LIMIT_PER_IP=1\n", nil)
	st := attachShadowStore(t, s)
	if got, burst := s.rateLimiter.Rate(); got != 1 || burst != 2 {
		t.Fatalf("boot limiter rate = (%v, %d), want (1, 2)", got, burst)
	}

	// Drive the knob through the overlay (the mutation path): derive from
	// mem + swap, exactly like handleSettingsPost does.
	newCfg, err := config.ApplyOverlay(*s.admin.CurrentConfig(), map[string]string{"RATE_LIMIT_PER_IP": "9"}, nil)
	if err != nil {
		t.Fatalf("ApplyOverlay: %v", err)
	}
	s.admin.EnqueueSettingsSpill(map[string]string{config.OverlayRowKey("RATE_LIMIT_PER_IP"): "9"}, nil)
	s.admin.ApplyReloadedConfig(&newCfg)

	// The swap must reach the live limiter (burst defaults to 2x rate).
	if got, burst := s.rateLimiter.Rate(); got != 9 || burst != 18 {
		t.Fatalf("limiter rate after applier swap = (%v, %d), want (9, 18)", got, burst)
	}
	if cfg := s.cfg.Load(); cfg.RateLimitPerIP != 9 {
		t.Fatalf("cfg.RateLimitPerIP after swap = %v, want 9", cfg.RateLimitPerIP)
	}
	s.admin.FlushSettingsSpill()
	if v, ok, err := st.GetSetting(config.OverlayRowKey("RATE_LIMIT_PER_IP")); err != nil || !ok || v != "9" {
		t.Fatalf("overlay RATE_LIMIT_PER_IP = %q,%v,%v, want 9,true,nil", v, ok, err)
	}

	// I4 at the applier level: an out-of-band .env edit (unapplied seed)
	// stays invisible to the next mutation — change-password derives from
	// mem, so the limiter keeps the overlay value, not the file's.
	env, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(env), "RATE_LIMIT_PER_IP=1", "RATE_LIMIT_PER_IP=7", 1)
	if updated == string(env) {
		t.Fatal("failed to rewrite RATE_LIMIT_PER_IP in .env fixture")
	}
	if err := os.WriteFile(".env", []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	form := strings.NewReader("current_password=secret123&new_password=newpass456")
	req := httptest.NewRequest(http.MethodPost, "/admin/api/change-password", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.admin.HandleAdminChangePassword(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("change-password status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got, _ := s.rateLimiter.Rate(); got != 9 {
		t.Fatalf("limiter rate after change-password = %v, want 9 (file edit must not leak in)", got)
	}
	if cfg := s.cfg.Load(); cfg.RateLimitPerIP != 9 {
		t.Fatalf("cfg.RateLimitPerIP after change-password = %v, want 9", cfg.RateLimitPerIP)
	}
}
