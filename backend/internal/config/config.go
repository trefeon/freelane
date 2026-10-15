// Package config loads and validates freelane configuration.
//
// Precedence: JSON config file (optional) < environment variables. Every key
// in the JSON file mirrors its environment variable name; values set in the
// environment always win. API keys are comma-separated lists in the
// environment and JSON arrays in the file.

package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Config is the fully-resolved, validated runtime configuration.
type Config struct {
	ListenAddr string
	APIKeys    []string
	AdminToken string // bearer token required for POST /admin/reload (defaults to "123456" when unset/empty)
	// DashboardRequireLogin is true = dashboard requires password
	// authentication (DASHBOARD_REQUIRE_LOGIN); defaults to true.
	DashboardRequireLogin bool
	// DashboardEnabled controls whether the embedded admin web UI is served
	// (DASHBOARD_ENABLED; default true). Set to false to disable all /admin
	// routes.
	DashboardEnabled bool
	DevToolsEnabled  bool
	LogFile          string
	LogLevel         string // "" (use -v/default) or debug|info|warn|error|trace
	LogFormat        string // "text" (default) or "json"
	LogAccess        bool   // true = per-request access log lines (LOG_ACCESS; default true, an empty .env line keeps it enabled)
	// ModelsAllow is the operator-set model allowlist (MODELS_ALLOW,
	// comma-separated). When non-empty, /v1/models lists only the allowed
	// ids and chat/messages/responses requests whose RESOLVED model (after
	// registry suffix stripping) is not listed are
	// rejected with 404 model_not_found ("model not allowed by
	// MODELS_ALLOW"). Empty = no restriction.
	ModelsAllow       []string
	CORSAllowedOrigin string // Access-Control-Allow-Origin for /v1/* responses (CORS_ALLOWED_ORIGIN; default "*")
	// RateLimitPerIP / RateLimitBurst cap client request rates per source IP
	// (RATE_LIMIT_PER_IP default 0 (disabled; e.g. 20 req/s);
	// RATE_LIMIT_BURST default 0 (defaults to 2 * RateLimitPerIP).
	RateLimitPerIP float64
	RateLimitBurst int
	// HTTPReadTimeout bounds reading the client request body
	// (HTTP_READ_TIMEOUT; 0 disables). Restart-only.
	HTTPReadTimeout time.Duration
	// EnvFile is the .env path actually loaded ("" when none existed).
	// Resolved via ResolveEnvFile: ./.env in the working
	// directory wins; otherwise the platform config dir is tried.
	EnvFile string
	// CompressPrompt enables optional prompt & context compression in the
	// request normalizer (COMPRESS_PROMPT; default off). Resolved once here
	// and passed to convert.Options so the per-chunk hot path never reads
	// the environment.
	CompressPrompt bool
	// CacheControlInjection enables DeepSeek prompt-cache cache_control
	// injection (CACHE_CONTROL_INJECTION; default on). See CompressPrompt.
	CacheControlInjection bool
	// ReasoningInContent is the think-tag label used to fold reasoning into
	// message content for clients that do not render a reasoning channel
	// (REASONING_IN_CONTENT; default "" = off). See CompressPrompt.
	ReasoningInContent string
}

// DefaultAdminToken is the default dashboard admin password ("123456") used when ADMIN_TOKEN is unconfigured or empty.
const DefaultAdminToken = "123456"

// Defaults for the dashboard log surface. DefaultLogConsoleWindow bounds the
// console's default view only (nothing is deleted); DefaultLogTableRetention
// is the age at which log_entries and request_records rows are purged.
const (
	DefaultLogConsoleWindow  = time.Hour
	DefaultLogTableRetention = 168 * time.Hour
)

func (c *Config) IsDefaultAdminToken() bool {
	return c != nil && c.AdminToken == DefaultAdminToken
}

// RequireLogin reports whether the admin dashboard enforces login authentication.
// It is true when DashboardRequireLogin is true and AdminToken is non-empty.
func (c *Config) RequireLogin() bool {
	return c != nil && c.DashboardRequireLogin && c.AdminToken != ""
}

// EnvFileCandidates returns the ordered candidate paths for the .env file.
// The working directory wins (./.env), matching the historic
// behavior and the README rule that cwd config is authoritative. When it
// does not exist, the platform config dir is tried:
//
//	linux:   $XDG_CONFIG_HOME/freelane/.env → ~/.config/freelane/.env
//	windows: %APPDATA%\freelane\.env
//	darwin:  ~/Library/Application Support/freelane/.env
func EnvFileCandidates() []string {
	candidates := []string{filepath.Join(".", ".env")}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return candidates
	}
	var dir string
	switch runtime.GOOS {
	case "windows":
		if appdata := os.Getenv("APPDATA"); strings.TrimSpace(appdata) != "" {
			dir = appdata
		} else {
			dir = filepath.Join(home, "AppData", "Roaming")
		}
	case "darwin":
		dir = filepath.Join(home, "Library", "Application Support")
	default:
		if xdg := os.Getenv("XDG_CONFIG_HOME"); strings.TrimSpace(xdg) != "" {
			dir = xdg
		} else {
			dir = filepath.Join(home, ".config")
		}
	}
	return append(candidates, filepath.Join(dir, "freelane", ".env"))
}

// ResolveEnvFile returns the first EXISTING candidate from
// EnvFileCandidates ("./.env" when present in the working directory — cwd
// wins), or "" when no candidate exists. A directory at a candidate path is
// still returned: readDotenv then fails the load (a ./.env directory must
// not silently disable the env file, legacy behavior). The resolved path is
// recorded on Config.EnvFile by Load so the startup banner can name the
// file actually read.
func ResolveEnvFile() string {
	for _, candidate := range EnvFileCandidates() {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// readDotenv parses a dotenv file: KEY=VALUE lines, blank lines and #
// comments skipped, surrounding whitespace trimmed. Quotes are only removed
// for a matching pair wrapping the value (an unmatched quote is kept as
// literal data); inline # comments are stripped from unquoted values but
// preserved inside quoted ones. Returns nil, nil when the file does not
// exist.
func readDotenv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return parseDotenv(data), nil
}

// parseDotenv splits .env content into KEY=VALUE pairs using the same lenient
// rules as readDotenv: blank lines and # comments skipped, single/double
// quotes stripped, unquoted trailing # comments trimmed.
func parseDotenv(data []byte) map[string]string {
	out := make(map[string]string)
	// Strip a leading UTF-8 BOM: PowerShell WriteAllText with a BOM-less
	// encoding must not be the only safe writer — a BOM on the first line
	// would corrupt the first key into "\ufeffKEY".
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		value = strings.TrimSpace(value)
		quoted := false
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				value = value[1 : 1+end]
				quoted = true
			}
		}
		if !quoted {
			if idx := strings.IndexByte(value, '#'); idx >= 0 {
				value = strings.TrimSpace(value[:idx])
			}
		}
		out[key] = value
	}
	return out
}

func splitList(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	return compactStrings(fields)
}

func compactStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range compactStrings(values) {
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
