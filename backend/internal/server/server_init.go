// Package server exposes the OpenAI-compatible HTTP surface of the
// gateway: POST /v1/chat/completions (stream + non-stream),
// POST /v1/responses, POST /v1/messages, GET /v1/models, GET /healthz and
// GET /metrics. Stdlib only.
//
// Responsibilities:
//   - optional client auth (Bearer / x-api-key exact match, constant-time)
//   - request sanitization via backend/internal/convert before the lane call
//   - keyless lane dispatch (ADR docs/decisions/keyless-lanes.md): a request
//     is served by the lane its model id names, or it is refused — the
//     pooled Freebuff side was excised with the Freebuff-removal workstream
//     (docs/decisions/freebuff-removal.md)
//   - error mapping to the OpenAI error shape, including the lane refusal
//     vocabulary (throttled / region-blocked / credential-demanding lanes)
//   - SSE relay (sanitized chunks + [DONE]) and non-streaming accumulation
//   - client-disconnect propagation to the lane (request context)
package server

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"freelane/backend/internal/admin"
	"freelane/backend/internal/config"
	"freelane/backend/internal/convert"
	"freelane/backend/internal/dashboard"
	"freelane/backend/internal/lanes"
	"freelane/backend/internal/lanewire"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/ratelimit"
	"freelane/backend/internal/reasoningcache"
	"freelane/backend/internal/store"
	"freelane/backend/internal/tokenestimate"
	"freelane/backend/internal/updatecheck"
)

// maxRequestBody caps the inbound chat-completions body (32MB).
const maxRequestBody = 32 << 20

// maxStreamLine caps one upstream SSE line the scanner will buffer.
const maxStreamLine = 16 << 20

// Server is the HTTP handler holder: routes are built by Handler(). cfg is an
// atomic pointer because /admin/reload swaps it while requests are in flight;
// every read site must Load() it once per request and use the local.
type Server struct {
	cfg     atomic.Pointer[config.Config]
	logger  *slog.Logger
	started time.Time

	// logs is the optional dashboard log viewer ring (nil = disabled); its
	// Counts feed freelane_proxy_log_events_total on /metrics.
	logs *logring.Handler

	// dash is the embedded admin UI (Svelte SPA + vendored assets).
	dash *dashboard.Dashboard
	// hist is the dashboard history store (nil = live-only views). Threaded
	// into the dashboard at construction; closed via Close on shutdown.
	hist *store.Store
	// admin owns the /admin surface (issue #250, package admin): the admin
	// handlers are methods on *admin.adminHandlers, not *Server, so the API
	// surface and the admin/dashboard surface do not share one mutable god
	// struct. The cookie signer lives inside it (built by NewHandlers).
	admin *admin.Handlers
	// configPath is the -config JSON path ("" when none); reloads re-apply it
	// so JSON overrides survive dashboard saves and /admin/reload.
	configPath string

	// version is the running release tag (""/dev for dev builds); the
	// dashboard badge compares it against the latest GitHub release (#50b).
	// updates is the cached latest-release checker (nil = no badge).
	version string
	updates *updatecheck.Checker

	// tokenEstimator counts tokens locally for /v1/messages/count_tokens
	// (nil only if the embedded codec failed to initialize at startup).
	tokenEstimator *tokenestimate.Estimator
	// reasoningCache caches reasoning content and signatures for tool calls across turns.
	reasoningCache *reasoningcache.Cache
	// rateLimiter caps client request rates per source IP.
	rateLimiter *ratelimit.Limiter
	// rateLimitRejections tracks total client requests rejected by the
	// local rate limiter.
	rateLimitRejections atomic.Int64

	// gates are the per-Server access-log quiescence gates (issue #252):
	// previously process-global, now owned per instance so two Servers do
	// not share one access gate.
	gates *accessGates

	// lanes is the keyless lane table (ADR docs/decisions/keyless-lanes.md).
	// The shipped default is the EMPTY registry; the boot path installs the
	// built-in table through WithLanes. Never nil after New.
	lanes *lanes.Registry
	// laneClients caches one lanewire.Client per lane id: a lane's endpoint is
	// fixed for the process lifetime, so its transport is built once rather
	// than per request.
	laneClientsMu sync.Mutex
	laneClients   map[string]*lanewire.Client
	// rateLimitDedupe gates identical (token, code, window) `request failed`
	// logs (D6): the first + every 50th occurrence fire; the counter always
	// increments so a silent burst stays countable, and the client response
	// is always written. Per-Server like the access gates (issue #252).
	rateLimitDedupe struct {
		mu sync.Mutex
		m  map[string]int64
	}
}

// convertOptions builds the per-request convert options from the live
// config (issue #277/#251): feature knobs resolved once (never per chunk)
// plus the per-Server reasoning lookup threaded through the call chain
// instead of a process-global hook.
func (s *Server) convertOptions() convert.Options {
	opts := convert.Options{
		MaxSchemaNodes:          convert.DefaultMaxSchemaNodes,
		CompressKeepLast:        convert.DefaultCompressKeepLast,
		CompressMaxContentBytes: convert.DefaultCompressMaxContentBytes,
		ReasoningLookup: func(toolID, content, toolCallsJSON string) (string, string, bool) {
			if s.reasoningCache == nil {
				return "", "", false
			}
			return s.reasoningCache.Get(toolID, content, toolCallsJSON)
		},
	}
	if cfg := s.cfg.Load(); cfg != nil {
		opts.CompressPrompt = cfg.CompressPrompt
		opts.CacheControlInjection = cfg.CacheControlInjection
		opts.ReasoningInContent = cfg.ReasoningInContent
	}
	return opts
}

// WithVersion wires the running release tag + update checker for the
// dashboard badge (issue #50b). A nil checker disables the badge.
func WithVersion(version string, updates *updatecheck.Checker) Option {
	return func(s *Server) {
		s.version = version
		s.updates = updates
	}
}

// WithHistory threads the dashboard history store into the embedded admin
// UI (ADR-0016). A nil store keeps every history view on live data.
func WithHistory(st *store.Store) Option {
	return func(s *Server) {
		s.hist = st
	}
}

// WithLanes installs the keyless lane table (ADR
// docs/decisions/keyless-lanes.md). A nil registry keeps the shipped empty
// table: no model is reachable and every /v1 request is refused with the
// model refusal copy.
func WithLanes(reg *lanes.Registry) Option {
	return func(s *Server) {
		if reg == nil {
			return
		}
		s.lanes = reg
		s.laneClients = nil
	}
}

// applyConfig swaps in a reloaded configuration.
func (s *Server) applyConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	s.cfg.Store(cfg)
}

// Option configures optional server features (release-version badge,
// history store, lane table).
type Option func(*Server)

// New builds the server over the configured keyless lane table. A nil logger
// falls back to slog.Default(). The started timestamp pins /v1/models
// "created" and /healthz uptime. logs is the optional dashboard log viewer
// ring (nil disables the /admin/logs page data). configPath is the -config
// JSON path the process was started with ("" = none), used by reloads so a
// dashboard save or /admin/reload re-applies the JSON overrides. opts
// configure optional features (release-version badge, history store, lane
// table).
func New(cfg *config.Config, logger *slog.Logger, logs *logring.Handler, configPath string, opts ...Option) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{logger: logger, started: time.Now(), configPath: configPath, logs: logs, gates: newAccessGates(), lanes: lanes.Default()}
	s.applyConfig(cfg)
	s.rateLimiter = ratelimit.New(cfg.RateLimitPerIP, cfg.RateLimitBurst, 10000)
	// The token estimator shares one o200k_base codec process-wide, so
	// count_tokens requests never rebuild the vocabulary.
	est, err := tokenestimate.New()
	if err != nil {
		logger.Warn("token estimator unavailable; /v1/messages/count_tokens will fail", "err", err)
	}
	s.tokenEstimator = est
	for _, opt := range opts {
		opt(s)
	}
	if cfg.DashboardEnabled {
		dashOpts := []dashboard.Option{dashboard.WithLaneCatalog(s.laneCatalogForDashboard)}
		if s.version != "" {
			dashOpts = append(dashOpts, dashboard.WithVersion(s.version, s.updates))
		}
		if s.hist != nil {
			dashOpts = append(dashOpts, dashboard.WithHistory(s.hist))
		}
		s.dash = dashboard.New(func() *config.Config { return s.cfg.Load() }, logger, logs, dashOpts...)
	}
	s.admin = admin.NewHandlers(admin.Deps{
		Logfunc:     func() *slog.Logger { return s.logger },
		CfgLoad:     s.cfg.Load,
		CfgStore:    s.applyConfig,
		ConfigPath:  configPath,
		Settings:    s.hist,
		RateLimiter: s.rateLimiter,
		HandleChat:  s.handleChat,
	})
	s.reasoningCache = reasoningcache.New(10000, 2*time.Hour)
	return s
}

// FlushSettingsSpill drains the settings WAL spill: every overlay delta
// enqueued before it returns applied. Tests asserting persisted rows call
// this after a mutation (production never needs it — Close drains).
func (s *Server) FlushSettingsSpill() { s.admin.FlushSettingsSpill() }

// Close flushes and releases server-owned resources: the settings spill
// first (so the last overlay deltas land before the store closes), then
// the dashboard history consumer and store. Safe to call on a server built
// without WithHistory.
func (s *Server) Close() error {
	s.admin.CloseSettingsSpill()
	if s.dash != nil {
		return s.dash.Close()
	}
	return nil
}
