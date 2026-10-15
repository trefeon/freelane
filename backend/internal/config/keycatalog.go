package config

// KeyDef describes one manageable configuration key for the admin settings
// UI. The catalog is the single description of the operator-facing env
// surface: the dashboard builds its form deterministically from it, so
// every key the config loader parses must be present here (enforced by
// TestCatalogCoversApplyDotenvKeys), and only documented keys may appear.
type KeyDef struct {
	// Key is the environment-variable name (also the JSON -config key).
	Key string `json:"key"`
	// Group is the UI section: "general", "pool", "quota", "upstream", or
	// "security". The dashboard renders groups in that fixed order.
	Group string `json:"group"`
	// Kind selects the form control: "bool", "select", "int", "text",
	// "secret", or "list".
	Kind string `json:"kind"`
	// Enum holds the select choices for kind "select" (empty otherwise).
	Enum []string `json:"enum,omitempty"`
	// Default is the documented default value ("" when unset).
	Default string `json:"default"`
	// RestartOnly marks keys that are snapshotted when the live clients,
	// log sinks, and listener are constructed at boot: a config save
	// reloads the in-memory config, but the live objects keep the values
	// they were built with until the process restarts. The set exactly
	// equals the admin surface's restartOnlyConfigKeys (enforced by
	// TestConfigCatalogRestartOnlyMatchesServer).
	RestartOnly bool   `json:"restart_only"`
	Secret      bool   `json:"secret"`
	Essential   bool   `json:"essential"`
	Hidden      bool   `json:"hidden,omitempty"`
	Description string `json:"description"`
}

// Catalog group names, in the order the UI renders them.
const (
	GroupGeneral  = "general"
	GroupPool     = "pool"
	GroupQuota    = "quota"
	GroupUpstream = "upstream"
	GroupSecurity = "security"
)

// catalogGroupOrder is the fixed UI section order (general, pool, quota,
// upstream, security) and the order the catalog is emitted in.
var catalogGroupOrder = []string{GroupGeneral, GroupPool, GroupQuota, GroupUpstream, GroupSecurity}

// Catalog returns the ordered configuration catalog: grouped by
// catalogGroupOrder, keys alphabetical within each group. The returned
// slice is a copy — callers may sort or annotate it without corrupting the
// source.
func Catalog() []KeyDef {
	return append([]KeyDef(nil), keyCatalog...)
}

// ConfigEnvKeys returns every environment variable config reads, derived
// from the catalog. It is the single source of truth for the operator env
// surface, so testutil can strip ambient proxy env vars without
// hand-maintaining a parallel list.
func ConfigEnvKeys() []string {
	keys := make([]string, 0, len(keyCatalog))
	for _, def := range keyCatalog {
		keys = append(keys, def.Key)
	}
	return keys
}

// keyCatalog is the single source of truth for the operator-facing env
// surface. Every key mirrored by applyDotenv and every env-only documented
// key must appear here exactly once (enforced by
// TestCatalogCoversApplyDotenvKeys).
var keyCatalog = []KeyDef{
	// ── general ──────────────────────────────────────────────────────────
	{
		Key: "DASHBOARD_ENABLED", Group: GroupGeneral, Kind: "bool", RestartOnly: true, Hidden: true,
		Default:     "true",
		Description: `Serve the embedded admin dashboard at /admin (false disables all /admin routes with 404). Restart-only: /admin routes are registered once at boot and cannot be torn down at runtime.`,
	},
	{
		Key: "DEVTOOLS_ENABLED", Group: GroupGeneral, Kind: "bool",
		Default:     "false",
		Description: `Show the Playground page in the admin dashboard: a manual prompt surface that posts one message through the real chat pipeline (streaming) so a lane model can be exercised end to end. Default off: it is a manual testing surface that hammers /v1/*.`,
	},
	{
		Key: "HTTP_READ_TIMEOUT", Group: GroupGeneral, Kind: "select", Enum: []string{"60s", "90s", "120s", "180s", "300s", "0"}, RestartOnly: true, Hidden: true,
		Default:     "60s",
		Description: `HTTP read timeout for client request bodies (far-away clients uploading large prompts/images need more; 0 disables). Set via container environment.`,
	},
	{
		Key: "LISTEN_ADDR", Group: GroupGeneral, Kind: "text", RestartOnly: true, Hidden: true,
		Default:     "127.0.0.1:3457",
		Description: `Host and port to bind (loopback by default; containers set :3457 for all interfaces). Set via container environment. The listener socket is bound once at boot and never re-binds on reload.`,
	},
	{
		Key: "LOG_ACCESS", Group: GroupGeneral, Kind: "bool",
		Default:     "true",
		Description: `Log one access line per HTTP request (healthz/metrics/OPTIONS are rate-limited to 1/min regardless).`,
	},
	{
		Key: "LOG_FILE", Group: GroupGeneral, Kind: "text", RestartOnly: true, Hidden: true,
		Default:     "",
		Description: `Append log lines to a file (e.g. ./logs/proxy.log); empty = stderr. Restart-only: the log sink is opened once at boot and a reload never re-opens it.`,
	},
	{
		Key: "LOG_FORMAT", Group: GroupGeneral, Kind: "select", Enum: []string{"text", "json"}, RestartOnly: true,
		Default:     "text",
		Description: `Log format: text (key=value, colored) or json (one JSON object per line). Restart-only: the logger is configured once at boot and a reload never reconfigures it.`,
	},
	{
		Key: "LOG_LEVEL", Group: GroupGeneral, Kind: "select", Enum: []string{"debug", "info", "warn", "error", "trace"}, Essential: true, RestartOnly: true,
		Default:     "debug",
		Description: `Log level. Release builds default to debug so GitHub error reports carry context out of the box; trace adds wire bodies. Restart-only: the logger is configured once at boot and a reload never reconfigures it.`,
	},

	// ── pool ─────────────────────────────────────────────────────────────
	{
		Key: "API_KEYS", Group: GroupPool, Kind: "list", Secret: true, Hidden: true,
		Default:     "",
		Description: `Comma-separated client keys required for /v1/* (empty = open). Managed in the Overview and Client API Keys section.`,
	},
	{
		Key: "RATE_LIMIT_BURST", Group: GroupPool, Kind: "int",
		Default:     "0",
		Description: `Burst request capacity per client IP (0 = defaults to 2 × RATE_LIMIT_PER_IP; negative rejects the config).`,
	},
	{
		Key: "RATE_LIMIT_PER_IP", Group: GroupPool, Kind: "text", Essential: true,
		Default:     "0",
		Description: `Requests/second allowed per client IP (0 = disabled; e.g. 20; negative or non-finite rejects the config).`,
	},

	// ── upstream ─────────────────────────────────────────────────────────
	{
		Key: "CACHE_CONTROL_INJECTION", Group: GroupUpstream, Kind: "bool",
		Default:     "true",
		Description: `Add {"type":"ephemeral"} cache_control to the stable context prefix on DeepSeek requests (prompt-cache cost reduction; default on). Set CACHE_CONTROL_INJECTION=false to disable.`,
	},
	{
		Key: "COMPRESS_PROMPT", Group: GroupUpstream, Kind: "bool",
		Default:     "false",
		Description: `Apply optional prompt & context compression: middle user/assistant turns beyond the trailing budget are dropped and summarized by one marker (default off).`,
	},
	{
		Key: "MODELS_ALLOW", Group: GroupUpstream, Kind: "list", Essential: true,
		Default:     "",
		Description: `Comma-separated model allowlist: when set, only these resolved model ids are served and any other request is rejected with 404 model_not_found. Empty = all models allowed.`,
	},
	{
		Key: "REASONING_IN_CONTENT", Group: GroupUpstream, Kind: "text",
		Default:     "",
		Description: `Fold reasoning_content into message content as <tag>...</tag> for clients that do not render a reasoning channel. "true" uses <think>; a tag word (e.g. "thinking") sets the label; empty/off disables.`,
	},

	// ── security ─────────────────────────────────────────────────────────
	{
		Key: "ADMIN_FORCE_SECURE_COOKIES", Group: GroupSecurity, Kind: "bool", Hidden: true,
		Default:     "false",
		Description: `Force Secure on the admin session and CSRF cookies even over plain HTTP (true/1/yes). Environment-only: read straight from the process environment with a .env fallback on every request, so a dashboard-saved value applies live unless the process env overrides it. Set it when terminating TLS at a reverse proxy that talks HTTP to the gateway.`,
	},
	{
		Key: "ADMIN_TOKEN", Group: GroupSecurity, Kind: "secret", Secret: true, Hidden: true,
		Default:     "123456",
		Description: `Login password for the admin dashboard and the bearer token POST /admin/reload requires. Managed via the Security settings card.`,
	},
	{
		Key: "CORS_ALLOWED_ORIGIN", Group: GroupSecurity, Kind: "text",
		Default:     "*",
		Description: `Access-Control-Allow-Origin for /v1/* responses.`,
	},
	{
		Key: "DASHBOARD_REQUIRE_LOGIN", Group: GroupSecurity, Kind: "bool",
		Default:     "true",
		Description: `Enforce password authentication for the admin dashboard. When false, loopback clients access the dashboard without login (open mode). When true, dashboard requires password. Defaults to true.`,
	},
}
