package admin

import (
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/dashboard"
	"io/fs"
	"net/http"
	"strings"
)

// RegisterAdminRoutes mounts every dashboard.AdminRoutes row on the mux.
// Each row's Auth level selects the wrapping middleware stack it has always
// carried (see dashboard.AdminRoute for the level semantics); POST and
// DELETE rows are additionally wired through the CSRF gate. A row whose
// Path has no handler mapping panics — the table and the mapper ship as
// one commit.
//
// Moved with the admin surface out of package server (gateway purge): d is
// the server's embedded dashboard, loadCfg reads its live config snapshot,
// and guard is its admin-token gate (the envelope-aware refusal stays on
// the server side).
func (a *adminHandlers) RegisterAdminRoutes(mux *http.ServeMux, d *dashboard.Dashboard, loadCfg func() *config.Config, guard func(http.Handler) http.HandlerFunc) {
	for _, r := range dashboard.AdminRoutes {
		h := a.routeHandler(r, d, loadCfg)
		// POST, PUT, and DELETE rows mutate state through the session cookie,
		// so all three carry the CSRF gate (GET rows are reads; the gate
		// itself skips GET/HEAD anyway).
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete {
			h = a.adminCSRF(h)
		}
		switch r.Auth {
		case dashboard.AuthNone:
			// No auth wrapper: login page, logout, static assets.
		case dashboard.AuthDashboard:
			h = a.dashboardAuth(h)
		case dashboard.AuthSensitive:
			h = a.adminSensitive(h)
			h = a.dashboardAuth(h)
		case dashboard.AuthAdminToken:
			h = a.adminSensitive(h)
			h = guard(h)
		default:
			panic("admin: unknown admin auth level " + r.Auth)
		}
		mux.Handle(r.Method+" "+r.Path, h)
	}
}

// routeHandler resolves one AdminRoutes row to its handler implementation,
// before auth wrapping. Unmapped paths panic: a table row without an
// implementation is a build invariant violation.
func (a *adminHandlers) routeHandler(r dashboard.AdminRoute, d *dashboard.Dashboard, loadCfg func() *config.Config) http.Handler {
	switch r.Method + " " + r.Path {
	case "POST /admin/reload":
		return http.HandlerFunc(a.handleReload)
	case "GET /admin/login":
		return http.HandlerFunc(a.handleAdminLogin)
	case "POST /admin/login":
		return http.HandlerFunc(a.handleAdminLogin)
	case "POST /admin/logout":
		return http.HandlerFunc(a.handleAdminLogout)
	case "GET /admin/api/overview":
		return d.APIHandler("overview")
	case "GET /admin/api/tokens":
		return d.APIHandler("tokens")
	case "GET /admin/api/events":
		return http.HandlerFunc(d.HandleEvents)
	case "GET /admin/api/probe-status":
		return d.APIHandler("probe-status")
	case "GET /admin/api/models":
		return d.APIHandler("models")
	case "GET /admin/api/traces":
		return d.APIHandler("traces")
	case "GET /admin/api/setup":
		return d.APIHandler("setup")
	case "GET /admin/api/config":
		return d.APIHandler("config")
	case "GET /admin/api/config/meta":
		return http.HandlerFunc(d.APIConfigMeta)
	case "GET /admin/api/settings":
		return http.HandlerFunc(a.handleSettingsGet)
	case "POST /admin/api/settings":
		return http.HandlerFunc(a.handleSettingsPost)
	case "DELETE /admin/api/settings/{key}":
		return http.HandlerFunc(a.handleSettingsDelete)
	case "GET /admin/api/pages/{id}":
		return http.HandlerFunc(a.handlePageStateGet)
	case "PUT /admin/api/pages/{id}":
		return http.HandlerFunc(a.handlePageStatePut)
	case "GET /admin/api/logs":
		return d.APIHandler("logs")
	case "GET /admin/api/quota/history":
		return d.APIHandler("quota/history")
	case "GET /admin/api/maturity/history":
		return d.APIHandler("maturity/history")
	case "GET /admin/api/logs/history":
		return d.APIHandler("logs/history")
	case "GET /admin/api/logs/rollup":
		return http.HandlerFunc(d.APILogsRollup)
	case "GET /admin/api/logs/export":
		return http.HandlerFunc(d.APILogsExport)
	case "POST /admin/api/logs/import":
		return http.HandlerFunc(d.APILogsImport)
	case "GET /admin/api/activity/rollup":
		return http.HandlerFunc(d.APIActivityRollup)
	case "GET /admin/api/activity/top":
		return http.HandlerFunc(d.APIActivityTop)
	case "GET /admin/api/metrics":
		return d.APIHandler("metrics")
	case "GET /admin/api/usage":
		return d.APIHandler("usage")
	case "GET /admin/api/version":
		return http.HandlerFunc(d.APIVersion)
	case "GET /admin/api/auth/status":
		return http.HandlerFunc(a.handleAdminAuthStatus)
	case "GET /admin/api/notices":
		return d.APIHandler("notices")
	case "GET /admin/api/ads/summary":
		return d.APIHandler("ads/summary")
	case "GET /admin/api/ads/legs":
		return d.APIHandler("ads/legs")
	case "GET /admin/api/pool/next-account":
		return http.HandlerFunc(d.APINextAccount)
	case "GET /admin/api/config/defaults":
		return http.HandlerFunc(d.APIConfigDefaults)
	case "GET /admin", "GET /admin/", "GET /admin/tokens", "GET /admin/models", "GET /admin/traces",
		"GET /admin/setup", "GET /admin/config", "GET /admin/logs", "GET /admin/metrics":
		// SPA shell routes: the gateway serves the Svelte app directly.
		return http.HandlerFunc(d.ServeSPA)
	case "GET /admin/playground":
		// Server-side DEVTOOLS_ENABLED gate: the playground shell is a
		// Dev Tools page; a direct GET must 404 when the knob is off.
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !loadCfg().DevToolsEnabled {
				d.RenderResult(w, http.StatusNotFound, false, "dev tools are disabled — set DEVTOOLS_ENABLED=true to enable the playground", "devtools_disabled")
				return
			}
			d.ServeSPA(w, r)
		})
	case "POST /admin/playground/chat":
		return http.HandlerFunc(a.handlePlaygroundChat)
	case "POST /admin/login/start":
		return http.HandlerFunc(a.handleLoginStart)
	case "GET /admin/login/status":
		return http.HandlerFunc(a.handleLoginStatus)
	case "POST /admin/config":
		return http.HandlerFunc(a.handleConfigSave)
	case "POST /admin/tokens/{id}/unlock":
		return http.HandlerFunc(a.handleTokenUnlock)
	case "POST /admin/tokens/{id}/lock":
		return http.HandlerFunc(a.handleTokenLock)
	case "POST /admin/tokens/{id}/unlock-lock":
		return http.HandlerFunc(a.handleTokenUnlockLock)
	case "POST /admin/tokens/{id}/finish":
		return http.HandlerFunc(a.handleTokenFinish)
	case "POST /admin/tokens/{id}/drop-session":
		return http.HandlerFunc(a.handleTokenDropSession)
	case "POST /admin/tokens/{id}/refund-refresh":
		return http.HandlerFunc(a.handleTokenRefundRefresh)
	case "POST /admin/tokens/{id}/test":
		return http.HandlerFunc(a.handleTokenTest)
	case "POST /admin/tokens/test-all":
		return http.HandlerFunc(a.handleTokensTestAll)
	case "POST /admin/tokens/streak-touch":
		return http.HandlerFunc(a.handleTokensStreakTouch)
	case "POST /admin/tokens/{id}/session":
		return http.HandlerFunc(a.handleTokenSpawnSession)
	case "POST /admin/tokens/add":
		return http.HandlerFunc(a.handleTokenAdd)
	case "POST /admin/tokens/remove":
		return http.HandlerFunc(a.handleTokenRemove)
	case "POST /admin/tokens/swap":
		return http.HandlerFunc(a.handleTokenSwap)
	case "POST /admin/diag":
		return http.HandlerFunc(a.handleDiag)
	case "POST /admin/api/change-password":
		return http.HandlerFunc(a.HandleAdminChangePassword)
	case "POST /admin/api/require-login":
		return http.HandlerFunc(a.handleAdminRequireLogin)
	case "POST /admin/smoke":
		return http.HandlerFunc(a.HandleSmoke)
	case "POST /admin/restart":
		return http.HandlerFunc(a.handleAdminRestart)
	case "GET /admin/assets/":
		return noDirListing(http.StripPrefix("/admin/assets/", http.FileServerFS(mustSubFS(dashboard.DistFS(), "assets"))))
	default:
		panic("admin: no admin handler for " + r.Method + " " + r.Path)
	}
}

// mustSubFS returns the named subtree of an embed.FS. The directory is
// embedded at compile time, so a missing subtree is an invariant violation,
// not a runtime condition.
func mustSubFS(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("dashboard: embedded subtree missing: " + err.Error())
	}
	return sub
}

// noDirListing rejects directory requests so FileServerFS never renders an
// index listing of the embedded assets.
func noDirListing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
