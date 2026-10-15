package admin

import (
	"bytes"
	"encoding/json"
	"freelane/backend/internal/config"
	"freelane/backend/internal/dashboard"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (a *adminHandlers) handlePlaygroundChat(w http.ResponseWriter, r *http.Request) {
	// Server-side DEVTOOLS_ENABLED gate: a direct POST must be
	// refused when the knob is off, matching the hidden UI page.
	if !a.cfgLoad().DevToolsEnabled {
		a.dash.RenderResult(w, http.StatusNotFound, false, "dev tools are disabled — set DEVTOOLS_ENABLED=true to enable the playground", "devtools_disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		a.dash.RenderResult(w, http.StatusBadRequest, false, "failed to read request: "+err.Error(), "invalid_json")
		return
	}
	var req dashboard.PlaygroundRequest
	if err := json.Unmarshal(body, &req); err != nil {
		a.dash.RenderResult(w, http.StatusBadRequest, false, "request must be a JSON object", "invalid_json")
		return
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Model == "" {
		a.dash.RenderResult(w, http.StatusBadRequest, false, "no model specified", "model_not_found")
		return
	}
	if req.Prompt == "" {
		req.Prompt = "ping"
	}
	// Build a chat-completions request and run it through the real handler
	// (streaming forced, exactly like /v1/chat/completions).
	chatBody := []byte(`{"model":` + strconv.Quote(req.Model) +
		`,"messages":[{"role":"user","content":` + strconv.Quote(req.Prompt) + `}],"stream":true}`)
	playReq := r.Clone(r.Context())
	playReq.Body = io.NopCloser(bytes.NewReader(chatBody))
	playReq.ContentLength = int64(len(chatBody))
	a.handleChat(w, playReq)
}

// ApplyReloadedConfig swaps the live snapshot to every consumer: the
// atomic config snapshot and the per-IP rate limiter. It is the sync
// applier (unified-store), never a reloader: mutations derive the
// candidate from mem via config.ApplyOverlay (no disk) and land it here in
// the same handler, so the next read already sees it. Every mutation and
// the explicit reload path must apply through this one method so no
// consumer is skipped — the change-password reload historically dropped
// the rate limiter.
func (a *adminHandlers) ApplyReloadedConfig(cfg *config.Config) {
	a.cfgStore(cfg)
	a.rateLimiter.SetRate(cfg.RateLimitPerIP, cfg.RateLimitBurst)
}

func (a *adminHandlers) handleReload(w http.ResponseWriter, r *http.Request) {
	a.logfunc().Info("admin reload requested", "remote", remoteHost(r), "path", r.URL.Path)
	// Serialize with the .env writers (the break-glass config save): the
	// reload re-reads the SAME file those writers mutate, and applying a
	// load raced against a save could store stale config over a just-saved
	// one (disk NEW, memory OLD).
	a.adminSaveMu.Lock()
	defer a.adminSaveMu.Unlock()
	newCfg, err := a.LoadConfig()
	if err != nil {
		a.logfunc().Warn("admin reload failed", "remote", remoteHost(r), "path", r.URL.Path, "err", err)
		a.dash.RenderResult(w, http.StatusInternalServerError, false, "failed to reload config: "+err.Error(), "reload_failed")
		return
	}
	a.ApplyReloadedConfig(&newCfg)
	a.logfunc().Info("config reloaded successfully", "remote", remoteHost(r), "path", r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"message": "configuration reloaded",
	})
}
