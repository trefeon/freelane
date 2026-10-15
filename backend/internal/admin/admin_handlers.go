package admin

// adminHandlers own the /admin surface (issue #250): every admin handler is
// a method on this struct instead of *Server, so the API/engine surface and
// the admin/dashboard surface no longer share one mutable god struct. The
// deps below are exactly what the admin handlers reach into; Server.New
// wires them once and server.adminHandler dispatches through s.admin.

import (
	"encoding/json"
	"freelane/backend/internal/config"
	"freelane/backend/internal/dashboard"
	"freelane/backend/internal/ratelimit"
	"freelane/backend/internal/store"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// Handlers is the cross-package name for the admin surface owner. The
// methods stay package-scoped except the explicitly exported seam
// (NewHandlers, RegisterAdminRoutes, and the test-hook accessors).
type Handlers = adminHandlers

type adminHandlers struct {
	// dash renders admin responses through the server's embedded dashboard.
	// Every method the handlers call on it (RenderResult and friends) is
	// receiver-safe, so a nil dashboard (dashboard disabled) still answers.
	dash *dashboard.Dashboard
	// logfunc reads the Server's CURRENT logger: tests replace it after
	// New (logging_wave2_test.newLoggingServer), so the admin surface must
	// follow it.
	logfunc    func() *slog.Logger
	cfgLoad    func() *config.Config
	cfgStore   func(*config.Config)
	configPath string

	adminAuth   *adminAuth
	adminSaveMu sync.Mutex
	// settings is the DB settings overlay store (ADR-0019): the same handle
	// as Server.hist (one SQLite file). Nil keeps the settings endpoints on
	// file/env/default with mutations 503.
	settings *store.Store
	// spill is the settings WAL drain (unified-store, Lane A): mutations
	// swap mem synchronously and persist the overlay delta behind via
	// enqueueSettingsSpill. Lazily started on first mutation (nil until
	// then); spillMu guards start/flush/close. Nil store means mem-only.
	spillMu    sync.Mutex
	spillState *settingsSpill
	// pages is the page-state mem snapshot (unified store, Lane D): reads
	// serve from mem, PUTs swap mem synchronously and spill to the DB
	// behind. Lazily built by admin_pages.go pageMem; nil until first use.
	// pagesMu also guards rebuilds when a.settings is swapped post-boot
	// (tests attaching a store after construction).
	pagesMu     sync.Mutex
	pages       *pageStateMem
	rateLimiter *ratelimit.Limiter
	// handleChat forwards the playground's synthetic chat request to the
	// normal chat pipeline (admin.go:handlePlaygroundChat).
	handleChat func(w http.ResponseWriter, r *http.Request)
}

func (a *adminHandlers) handleAdminRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Validate configuration before restart to prevent exiting on broken settings
	if _, err := a.LoadConfig(); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(dashboard.RestartResponse{
			Message: "Config validation failed — aborting restart: " + err.Error(),
		})
		return
	}

	a.logfunc().Info("admin restart initiated via dashboard", "remote", remoteHost(r))

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(dashboard.RestartResponse{
		Message: "Gateway process restart initiated.",
		OK:      true,
	})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	go func() {
		time.Sleep(200 * time.Millisecond)
		restartProcess()
	}()
}

// Deps wires one Handlers set. Every field mirrors the adminHandlers field
// of the same name; the server fills them from its live objects in New and
// the admin cookie signer is built inside NewHandlers so no caller
// assembles auth state by hand.
type Deps struct {
	Logfunc     func() *slog.Logger
	CfgLoad     func() *config.Config
	CfgStore    func(*config.Config)
	ConfigPath  string
	Settings    *store.Store
	RateLimiter *ratelimit.Limiter
	HandleChat  func(w http.ResponseWriter, r *http.Request)
}

// NewHandlers builds the admin surface over d.
func NewHandlers(d Deps) *adminHandlers {
	return &adminHandlers{
		logfunc:     d.Logfunc,
		cfgLoad:     d.CfgLoad,
		cfgStore:    d.CfgStore,
		configPath:  d.ConfigPath,
		settings:    d.Settings,
		adminAuth:   newAdminAuth(),
		rateLimiter: d.RateLimiter,
		handleChat:  d.HandleChat,
	}
}

// CurrentConfig reports the live config snapshot the handlers route from.
// Test hook: server-package tests assert mem-visible mutations through it.
func (a *adminHandlers) CurrentConfig() *config.Config { return a.cfgLoad() }

// AttachStore threads a settings store into handlers built without one
// (tests attaching a DB overlay after construction).
func (a *adminHandlers) AttachStore(st *store.Store) { a.settings = st }

// remoteHost returns the client host without the port. Duplicate of the
// server access-log helper (same package split as the admin surface):
// the admin package must not import the server package for one line.
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
