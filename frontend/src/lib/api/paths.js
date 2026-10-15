/**
 * Central endpoint map for the freelane dashboard SPA.
 *
 * Every admin route this app talks to is declared here once. Components
 * import from this file instead of hardcoding paths, so a path or method
 * change is a single edit here. Paths are full literals (never composed),
 * so the server-side route-parity check can scan this file and verify each
 * endpoint is registered by the gateway.
 *
 * Lane era (S4): the pooled-era endpoint families (tokens, pool next-account,
 * maturity, quota, ads, setup, notices, metrics) died with their backend in
 * the Freebuff removal; only the surviving keyless-lane surface is mapped.
 */

/** URL prefix of the dashboard SPA and its admin API. */
export const adminRoot = "/admin";

/** JSON admin API endpoints (GET). */
export const adminApi = {
  lanes: "/admin/api/lanes",
  traces: "/admin/api/traces",
  config: "/admin/api/config",
  configMeta: "/admin/api/config/meta",
  configDefaults: "/admin/api/config/defaults",
  settings: "/admin/api/settings",
  settingsSave: "/admin/api/settings",
  settingsDelete: (key) => `/admin/api/settings/${key}`,
  pageState: (idx) => `/admin/api/pages/${idx}`,
  logs: "/admin/api/logs",
  logsHistory: "/admin/api/logs/history",
  usage: "/admin/api/usage",
  version: "/admin/api/version",
  authStatus: "/admin/api/auth/status",
  changePassword: "/admin/api/change-password",
  events: "/admin/api/events",
};

/**
 * Admin mutation endpoints (POST). GET /admin/login is the SPA's own route
 * (Login.svelte), not a JSON endpoint.
 */
export const adminActions = {
  login: "/admin/login",
  logout: "/admin/logout",
  configSave: "/admin/config",
  restart: "/admin/restart",
};

/**
 * Playground probe endpoint (POST): one prompt through the real chat
 * pipeline with streaming forced. Gated server-side by DEVTOOLS_ENABLED.
 */
export const playgroundChat = "/admin/playground/chat";
