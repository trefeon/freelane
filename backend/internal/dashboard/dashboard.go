// Package dashboard serves the embedded admin web UI: a single-binary,
// modern Svelte 5 + Tailwind control panel for the gateway (config, settings,
// logs, traces, usage). Static assets and templates are vendored and embedded
// via go:embed — no runtime CDN, no runtime Node.js dependency, and zero
// external network calls.
package dashboard

import (
	"encoding/json"
	"freelane/backend/internal/config"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/store"
	"freelane/backend/internal/updatecheck"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
)

// Dashboard renders the admin UI over the live config snapshot, the log
// ring, and the history store.
type Dashboard struct {
	cfg    func() *config.Config // returns the current (hot-reloadable) config
	events *eventStreamHub
	logger *slog.Logger
	logs   *logring.Handler // dashboard log viewer source (nil = disabled)
	// hist is the history store (nil = live-only). Set once via
	// WithHistory; the spill consumer below drains into it.
	hist         *store.Store
	spillCh      chan spillItem
	spillDone    chan struct{}
	spillWg      sync.WaitGroup
	spillDropped atomic.Int64
	// spillDroppedByKind counts buffer-full drops per history table; the
	// total above stays the consumer-health signal.
	spillDroppedByKind [spillKindCount]atomic.Int64
	// spillSeq numbers staged items; the pending overlay below merges them
	// into readers so a mutation is visible to the next read synchronously
	// while persistence rides the background batch.
	spillSeq atomic.Uint64
	pendMu   sync.Mutex
	pend     []spillItem
	// version is the running release tag ("" / "dev" for dev builds) and
	// updates is the release-update indicator (issue #50b); the layout
	// shows a badge when a newer GitHub release exists. Both may be left
	// unset (no badge).
	version string
	updates *updatecheck.Checker

	// laneCatalog supplies GET /admin/api/lanes (dashboard_lanes.go). It is
	// wired by the server from the lane registry + MODELS_ALLOW; nil keeps
	// the honest empty answer, so this package never imports the lane
	// table.
	laneCatalog func() LaneCatalog

	// usageRing is the in-memory token-usage log backing GET /admin/api/usage
	// (dashboard_usage.go). RecordUsage appends from the chat path,
	// usageData snapshots under usageMu. A true ring: once at
	// maxUsageRecords it overwrites the slot at usageHead and advances
	// (O(1), zero-alloc). History resets on restart by design (zero knobs).
	usageMu   sync.Mutex
	usageRing []UsageRecord
	// usageHead is the oldest record's index once the ring is full (0 while
	// it is still filling); usageRingOrdered reads through it.
	usageHead int
}

// Option configures optional Dashboard features (version + update checker).
type Option func(*Dashboard)

// WithVersion wires the running release tag and the update checker for the
// header badge (issue #50b). Nil checker disables the badge.
func WithVersion(version string, updates *updatecheck.Checker) Option {
	return func(d *Dashboard) {
		d.version = version
		d.updates = updates
	}
}

// New builds the dashboard. cfg must return the current configuration — the
// server passes its atomic pointer loader so /admin/reload is reflected
// immediately. A nil logger falls back to slog.Default(). logs is the
// optional log viewer ring (nil hides the /admin/logs page data).
func New(cfg func() *config.Config, logger *slog.Logger, logs *logring.Handler, opts ...Option) *Dashboard {
	if logger == nil {
		logger = slog.Default()
	}
	d := &Dashboard{cfg: cfg, logger: logger, logs: logs, events: newEventStreamHub()}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// releaseURL is where the update badge points (the releases page).
const releaseURL = "https://github.com/trefeon/freelane-proxy/releases"

// APIHandler returns a handler that writes the named view model as JSON.
func (d *Dashboard) APIHandler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		data := d.dataFor(name, r)
		_ = json.NewEncoder(w).Encode(data)
	}
}

// APIConfigMeta returns the configuration catalog as a JSON array: the
// ordered list of operator-facing keys (key, group, kind, enum, default,
// restart_only, secret, description). The settings UI builds its form
// deterministically from it, so the array is the single description of the
// env surface. Auth wrapping (dashboardAuth) is applied by the route table.
func (d *Dashboard) APIConfigMeta(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(config.Catalog())
}

// APIVersion returns the running version and update check result as JSON.
func (d *Dashboard) APIVersion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	resp := VersionResponse{
		CurrentVersion: d.version,
		UpdateURL:      releaseURL,
	}
	if d.version != "" && d.updates != nil && r.Context() != nil {
		if r.URL != nil && r.URL.Query().Get("force") == "true" {
			d.updates.Invalidate()
		}
		if latest, err := d.updates.Latest(r.Context()); err == nil && latest != "" {
			resp.LatestVersion = latest
			if updatecheck.UpdateAvailable(d.version, latest) {
				resp.HasUpdate = true
			}
		}
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// dataFor resolves the page data for a named content template.
func (d *Dashboard) dataFor(name string, r *http.Request) any {
	switch name {
	case "config":
		return d.configData()
	case "logs":
		return d.logsData(r)
	case "logs/history":
		return d.logsHistoryData(r)
	case "traces":
		return d.tracesData()
	case "usage":
		return d.usageData(r)
	default:
		return nil
	}
}
