package server

// Unified-store behavioral invariants (ADR docs/decisions/unified-store.md):
// every lane proves all four. Config plane owns the settings/token/
// password mutations (overlay + sync mem swap + WAL spill).

import (
	"freelane/backend/internal/config"
	"freelane/backend/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unifiedServer builds a single-token server with a temp .env seed and an
// attached settings store, returning the server, the store, and the seed
// bytes for I4 comparisons.
func unifiedServer(t *testing.T, seed string) (*Server, *store.Store, []byte) {
	t.Helper()
	s := newReviewFixServer(t, seed, nil)
	st := attachShadowStore(t, s)
	before, err := os.ReadFile(filepath.Join(".", ".env"))
	if err != nil {
		t.Fatalf("read seed .env: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, st, before
}

func unifiedPost(t *testing.T, h http.Handler, cookie *http.Cookie, path, payload string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	req.RemoteAddr = "127.0.0.1:4321"
	req.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestUnifiedI1_MutationVisibleSynchronously: a settings POST is visible to
// the next read synchronously — mem swapped in the same handler, BEFORE any
// spill drain (no flush anywhere in this test).
func TestUnifiedI1_MutationVisibleSynchronously(t *testing.T) {
	s, _, _ := unifiedServer(t, "LOG_LEVEL=info\nADMIN_TOKEN=secretPass123\n")
	h := s.Handler()
	cookie := shadowLogin(t, h, "secretPass123")

	rec := unifiedPost(t, h, cookie, "/admin/api/settings", `{"key":"LOG_FORMAT","value":"json"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings POST status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Synchronous visibility, no flush: mem already swapped...
	if got := s.admin.CurrentConfig().LogFormat; got != "json" {
		t.Fatalf("mem LogFormat = %q, want json before any spill drain", got)
	}
	// ...and the next read serves it.
	req := httptest.NewRequest(http.MethodGet, "/admin/api/settings", nil)
	req.AddCookie(cookie)
	req.RemoteAddr = "127.0.0.1:4321"
	req.Host = "127.0.0.1:3457"
	get := httptest.NewRecorder()
	h.ServeHTTP(get, req)
	if get.Code != http.StatusOK {
		t.Fatalf("settings GET status = %d, want 200", get.Code)
	}
	if !strings.Contains(get.Body.String(), "json") {
		t.Errorf("settings GET missing the just-mutated json value (pre-flush): %s", get.Body.String())
	}
}

// TestUnifiedI2_NoDiskOnRequestPath: with the spill drain paused, a
// mutation still applies synchronously (mem + response) while the store
// stays untouched — the handler performed zero synchronous writes
// (write-absence counting, not timing).
func TestUnifiedI2_NoDiskOnRequestPath(t *testing.T) {
	s, st, _ := unifiedServer(t, "LOG_LEVEL=info\nADMIN_TOKEN=secretPass123\n")
	h := s.Handler()
	cookie := shadowLogin(t, h, "secretPass123")

	resume := s.admin.PauseSpill()
	rec := unifiedPost(t, h, cookie, "/admin/api/settings", `{"key":"LOG_FORMAT","value":"json"}`)
	if rec.Code != http.StatusOK {
		resume()
		t.Fatalf("settings POST status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := s.admin.CurrentConfig().LogFormat; got != "json" {
		resume()
		t.Fatalf("mem LogFormat = %q, want json while spill paused", got)
	}
	// Drain paused: nothing may have reached the store.
	if rows, err := st.ListSettings(); err != nil {
		resume()
		t.Fatalf("ListSettings: %v", err)
	} else if len(rows) != 0 {
		resume()
		t.Fatalf("store holds %d rows while spill paused, want 0 (no sync disk): %v", len(rows), rows)
	}
	resume()
	// After resume + drain, the delta lands (durability without the
	// request path ever blocking on it).
	s.admin.FlushSettingsSpill()
	if v, ok, err := st.GetSetting(config.OverlayRowKey("LOG_FORMAT")); err != nil || !ok || v != "json" {
		t.Errorf("LOG_FORMAT row = %q,%v,%v after drain, want json,true,nil", v, ok, err)
	}
}

// TestUnifiedI3_RestartRecovers: after the drain, a simulated reboot
// (ListSettings → OverlayFromRows → LoadOpts, the cli_serve boot path)
// recovers the knob rows written through the overlay.
func TestUnifiedI3_RestartRecovers(t *testing.T) {
	s, st, _ := unifiedServer(t, "LOG_LEVEL=info\nADMIN_TOKEN=secretPass123\n")
	h := s.Handler()
	cookie := shadowLogin(t, h, "secretPass123")

	rec := unifiedPost(t, h, cookie, "/admin/api/settings", `{"key":"LOG_FORMAT","value":"json"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings POST status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// A second writer through the overlay path (the persist shape is this
	// lane's): MODELS_ALLOW converging to one id.
	set := map[string]string{config.OverlayRowKey("MODELS_ALLOW"): "kilo/nvidia/nemotron-3-super-120b-a12b:free"}
	if _, err := s.admin.OverlayWrite(set, nil, nil); err != nil {
		t.Fatalf("overlayWrite models: %v", err)
	}
	s.admin.FlushSettingsSpill()

	rows, err := st.ListSettings()
	if err != nil {
		t.Fatalf("ListSettings: %v", err)
	}
	rebooted, err := config.LoadOpts("", config.LoadOptions{Overlay: config.OverlayFromRows(rows)})
	if err != nil {
		t.Fatalf("reboot LoadOpts: %v", err)
	}
	if rebooted.LogFormat != "json" {
		t.Errorf("rebooted LogFormat = %q, want json", rebooted.LogFormat)
	}
	if len(rebooted.ModelsAllow) != 1 || rebooted.ModelsAllow[0] != "kilo/nvidia/nemotron-3-super-120b-a12b:free" {
		t.Errorf("rebooted ModelsAllow = %v, want the single overlay id", rebooted.ModelsAllow)
	}
}

// TestUnifiedI4_EnvNeverWrittenNeverReread: mutations across the owned
// writers (settings knob, secret rows) leave the .env bytes identical;
// reads keep working with the .env removed post-boot.
func TestUnifiedI4_EnvNeverWrittenNeverReread(t *testing.T) {
	s, st, before := unifiedServer(t, "LOG_LEVEL=info\nADMIN_TOKEN=secretPass123\n")
	h := s.Handler()
	cookie := shadowLogin(t, h, "secretPass123")

	envIdentical := func(stage string) {
		t.Helper()
		after, err := os.ReadFile(filepath.Join(".", ".env"))
		if err != nil {
			t.Fatalf("%s: read .env: %v", stage, err)
		}
		if string(after) != string(before) {
			t.Errorf("%s mutated .env:\nbefore %q\nafter  %q", stage, before, after)
		}
	}

	// 1. Settings knob.
	if rec := unifiedPost(t, h, cookie, "/admin/api/settings", `{"key":"LOG_FORMAT","value":"json"}`); rec.Code != http.StatusOK {
		t.Fatalf("settings POST status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// 2. Password/overlay rows (persist shape; the cookie refresh is the
	// handler's).
	pwSet := map[string]string{
		config.OverlayRowKey("ADMIN_TOKEN"):             "rotatedPass789",
		config.OverlayRowKey("DASHBOARD_REQUIRE_LOGIN"): "true",
	}
	newCfg, err := s.admin.OverlayWrite(pwSet, nil, nil)
	if err != nil {
		t.Fatalf("overlayWrite password: %v", err)
	}
	s.admin.ApplyReloadedConfig(&newCfg)
	s.admin.FlushSettingsSpill()

	envIdentical("mutations")
	if got := s.admin.CurrentConfig().LogFormat; got != "json" {
		t.Errorf("mem LogFormat = %q, want json", got)
	}

	// The file is gone post-boot: reads still serve from mem + overlay.
	if err := os.Remove(filepath.Join(".", ".env")); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/admin/api/settings", nil)
	req.AddCookie(cookie)
	req.RemoteAddr = "127.0.0.1:4321"
	req.Host = "127.0.0.1:3457"
	get := httptest.NewRecorder()
	h.ServeHTTP(get, req)
	if get.Code != http.StatusOK {
		t.Fatalf("settings GET without .env status = %d, want 200", get.Code)
	}
	if !strings.Contains(get.Body.String(), "json") {
		t.Errorf("settings GET without .env lost the overlay value: %s", get.Body.String())
	}
	if got := s.admin.CurrentConfig().AdminToken; got != "rotatedPass789" {
		t.Errorf("mem AdminToken without .env = %q, want rotated", got)
	}
	_ = st
}
