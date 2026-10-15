package admin

import (
	"encoding/json"
	"freelane/backend/internal/config"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdminRestart(t *testing.T) {
	var restarted atomic.Bool
	oldRestart := restartProcess
	restartProcess = func() {
		restarted.Store(true)
	}
	defer func() {
		restartProcess = oldRestart
	}()

	admin := &adminHandlers{
		cfgLoad: func() *config.Config {
			return &config.Config{}
		},
		logfunc: func() *slog.Logger {
			return slog.Default()
		},
	}

	// 1. GET is rejected with 405 Method Not Allowed
	req := httptest.NewRequest(http.MethodGet, "/admin/restart", nil)
	rec := httptest.NewRecorder()
	admin.handleAdminRestart(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /admin/restart = %d, want 405", rec.Code)
	}

	// 2. Valid POST returns 200 and initiates restart
	req = httptest.NewRequest(http.MethodPost, "/admin/restart", nil)
	rec = httptest.NewRecorder()
	admin.handleAdminRestart(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /admin/restart = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var res struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !res.OK {
		t.Errorf("OK = false, want true")
	}

	// Wait for goroutine to invoke restartProcess
	time.Sleep(300 * time.Millisecond)
	if !restarted.Load() {
		t.Errorf("restartProcess was not called")
	}
}

func TestAdminRestartRejectsInvalidConfig(t *testing.T) {
	var restarted atomic.Bool
	oldRestart := restartProcess
	restartProcess = func() {
		restarted.Store(true)
	}
	defer func() {
		restartProcess = oldRestart
	}()

	// Break validation through the same env the handler loads: the
	// restart must abort before responding 200 or exiting.
	t.Setenv("LOG_LEVEL", "bogus")

	admin := &adminHandlers{
		cfgLoad: func() *config.Config {
			return &config.Config{}
		},
		logfunc: func() *slog.Logger {
			return slog.Default()
		},
	}

	req := httptest.NewRequest(http.MethodPost, "/admin/restart", nil)
	rec := httptest.NewRecorder()
	admin.handleAdminRestart(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /admin/restart with invalid config = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	time.Sleep(300 * time.Millisecond)
	if restarted.Load() {
		t.Errorf("restartProcess was called despite config validation failure")
	}
}

// TestAdminRestartOnlyKeysPinned pins the surviving restart-only knobs
// (logger, listener, dashboard toggle, client-body timeout): a dashboard
// save must report them as restart-required (changedRestartOnlyKeys drives
// that response) instead of silently no-op'ing on the live objects.
func TestAdminRestartOnlyKeysPinned(t *testing.T) {
	for _, key := range []string{
		"HTTP_READ_TIMEOUT",
		"DASHBOARD_ENABLED",
		"LISTEN_ADDR",
		"LOG_LEVEL",
		"LOG_FORMAT",
		"LOG_FILE",
	} {
		found := false
		for _, k := range restartOnlyConfigKeys {
			if k == key {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s missing from restartOnlyConfigKeys", key)
		}
	}

	old := &config.Config{
		HTTPReadTimeout: 250 * time.Millisecond,
		LogLevel:        "info",
	}
	newCfg := *old
	newCfg.HTTPReadTimeout = 30 * time.Second
	newCfg.LogLevel = "warn"
	want := map[string]bool{"HTTP_READ_TIMEOUT": true, "LOG_LEVEL": true}
	for _, k := range changedRestartOnlyKeys(old, &newCfg) {
		if !want[k] {
			t.Errorf("changedRestartOnlyKeys reported unexpected %q", k)
			continue
		}
		delete(want, k)
	}
	for k := range want {
		t.Errorf("changedRestartOnlyKeys missed %q", k)
	}
}
