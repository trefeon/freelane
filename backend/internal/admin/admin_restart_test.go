package admin

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/config"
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

// TestAdminRunsKnobsRestartOnlyPinned pins the five runs.Options knobs in
// the server's restart-only set: a dashboard save must report them as
// restart-required (changedRestartOnlyKeys drives that response) instead of
// silently no-op'ing on the live runs managers.
func TestAdminRunsKnobsRestartOnlyPinned(t *testing.T) {
	for _, key := range []string{
		"ROTATION_INTERVAL",
		"RUN_FINISH_QUEUE_SIZE",
		"RUN_FINISH_INLINE_TIMEOUT",
		"RUNS_DRAIN_QUEUE_CAP",
		"RUNS_DRAIN_TTL",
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
		RotationInterval:       6 * time.Hour,
		RunFinishQueueSize:     64,
		RunFinishInlineTimeout: 250 * time.Millisecond,
		RunsDrainQueueCap:      64,
		RunsDrainTTL:           10 * time.Minute,
	}
	newCfg := *old
	newCfg.RotationInterval = time.Hour
	newCfg.RunFinishQueueSize = 128
	want := map[string]bool{"ROTATION_INTERVAL": true, "RUN_FINISH_QUEUE_SIZE": true}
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
