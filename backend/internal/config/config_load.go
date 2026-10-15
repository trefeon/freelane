package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LoadOptions configures LoadOpts.
type LoadOptions struct {
	// Overlay is the DB settings overlay (ADR-0019): canonical KEY -> raw
	// VALUE pairs applied after the .env file and before the process
	// environment, so UI-persisted knobs beat the file without rewriting
	// it while explicit process env keeps winning. Secrets are
	// overlay-addressable (the DB file holds them at mode 0600); the
	// env-only keys (SettingsBlockedKeys: LOG_FILE, HTTP_READ_TIMEOUT)
	// have inert rows, filtered before they apply. Nil or empty behaves
	// like Load.
	Overlay map[string]string
	// SkipFiles drops the JSON -config and .env file tiers (unified-store:
	// files are boot seed only, never re-read on the mutation path).
	// Defaults + Overlay + process env still apply with full validation,
	// and EnvFile reports "" since no file was consulted. Boot and the
	// explicit /admin/reload path leave this false.
	SkipFiles bool
}

// Load resolves configuration from the optional JSON file at configPath
// ("" skips the file), the optional ./.env file (when present), and
// environment overrides, then validates it. Precedence, lowest to highest:
// built-in defaults < JSON file (-config) < ./.env < real environment
// (.env is an environment file, so it follows the README rule that the
// environment overrides the JSON config).
func Load(configPath string) (Config, error) {
	return LoadOpts(configPath, LoadOptions{})
}

// LoadOpts is Load with additional load-time options.
func LoadOpts(configPath string, opts LoadOptions) (Config, error) {
	var raw rawConfig
	if opts.SkipFiles {
		// Unified-store mutation path: files are boot seed only, never
		// re-read. Defaults + Overlay + process env with full validation.
		raw = defaultRawConfig()
	} else {
		var err error
		raw, err = loadRaw(configPath)
		if err != nil {
			return Config{}, err
		}
	}
	envFileUsed := ""
	if !opts.SkipFiles {
		envFileUsed = ResolveEnvFile()
		if err := applyDotenv(&raw, envFileUsed); err != nil {
			return Config{}, err
		}
	}
	// DB settings overlay (ADR-0019): beats the file, loses to explicit
	// process env (applied below).
	applySettingsOverlay(&raw, opts.Overlay)

	overrideString(&raw.ListenAddr, "LISTEN_ADDR")
	overrideString(&raw.HTTPReadTimeout, "HTTP_READ_TIMEOUT")
	overrideCSV(&raw.APIKeys, "API_KEYS")
	overrideString(&raw.AdminToken, "ADMIN_TOKEN")
	overrideBool(&raw.DevToolsEnabled, "DEVTOOLS_ENABLED")
	overrideString(&raw.LogFile, "LOG_FILE")
	overrideString(&raw.LogLevel, "LOG_LEVEL")
	overrideString(&raw.LogFormat, "LOG_FORMAT")
	overrideBool(&raw.LogAccess, "LOG_ACCESS")
	overrideString((*string)(&raw.ModelsAllow), "MODELS_ALLOW")
	overrideString(&raw.CORSAllowedOrigin, "CORS_ALLOWED_ORIGIN")
	overrideFloat(&raw.RateLimitPerIP, "RATE_LIMIT_PER_IP")
	overrideInt(&raw.RateLimitBurst, "RATE_LIMIT_BURST")
	overrideBool(&raw.DashboardEnabled, "DASHBOARD_ENABLED")
	overrideBool(&raw.DashboardRequireLogin, "DASHBOARD_REQUIRE_LOGIN")
	// Convert feature-translation modes: COMPRESS_PROMPT,
	// CACHE_CONTROL_INJECTION and REASONING_IN_CONTENT are resolved once
	// here (so the dashboard config form and /admin/reload swaps apply) and
	// handed to convert.Options at request time.
	overrideString(&raw.CompressPrompt, "COMPRESS_PROMPT")
	overrideString(&raw.CacheControlInjection, "CACHE_CONTROL_INJECTION")
	overrideString(&raw.ReasoningInContent, "REASONING_IN_CONTENT")

	httpReadTimeout, err := parseDuration(raw.HTTPReadTimeout, "HTTP_READ_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	// RATE_LIMIT_PER_IP / RATE_LIMIT_BURST: per-source-IP rate
	// limiter to protect the gateway from bursts and spam. 0 = disabled.
	rateLimitPerIP := 0.0
	if raw.RateLimitPerIP != nil {
		rateLimitPerIP = *raw.RateLimitPerIP
	}
	rateLimitBurst := 0
	if raw.RateLimitBurst != nil {
		rateLimitBurst = *raw.RateLimitBurst
	}

	// Saved pool/upstream values from an older build (AUTH_TOKENS,
	// SAFE_MODE, pool routing, session persistence, webhooks, ...) are
	// tolerated as unknown keys and ignored.

	// LOG_FORMAT default: empty means the text format (the historic output).
	logFormat := strings.TrimSpace(raw.LogFormat)
	if logFormat == "" {
		logFormat = "text"
	}

	dashboardRequireLogin := raw.DashboardRequireLogin
	adminToken := strings.TrimSpace(raw.AdminToken)
	if !dashboardRequireLogin || strings.EqualFold(adminToken, "none") || strings.EqualFold(adminToken, "off") || strings.EqualFold(adminToken, "false") {
		dashboardRequireLogin = false
		adminToken = ""
	} else if adminToken == "" {
		adminToken = DefaultAdminToken
	}

	cfg := Config{
		ListenAddr:            strings.TrimSpace(raw.ListenAddr),
		APIKeys:               dedupeStrings(raw.APIKeys),
		AdminToken:            adminToken,
		DashboardRequireLogin: dashboardRequireLogin,
		DashboardEnabled:      raw.DashboardEnabled,
		DevToolsEnabled:       raw.DevToolsEnabled,
		LogFile:               strings.TrimSpace(raw.LogFile),
		LogLevel:              strings.TrimSpace(raw.LogLevel),
		LogFormat:             logFormat,
		LogAccess:             raw.LogAccess,
		ModelsAllow:           splitList(string(raw.ModelsAllow)),
		CORSAllowedOrigin:     strings.TrimSpace(raw.CORSAllowedOrigin),
		RateLimitPerIP:        rateLimitPerIP,
		RateLimitBurst:        rateLimitBurst,
		HTTPReadTimeout:       httpReadTimeout,
		EnvFile:               envFileUsed,
		CompressPrompt:        parseCompressPrompt(raw.CompressPrompt),
		CacheControlInjection: parseCacheControlInjection(raw.CacheControlInjection),
		ReasoningInContent:    parseReasoningInContent(raw.ReasoningInContent),
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func loadRaw(configPath string) (rawConfig, error) {
	cfg := defaultRawConfig()

	if configPath != "" {
		path, err := filepath.Abs(configPath)
		if err != nil {
			return rawConfig{}, fmt.Errorf("resolve config path: %w", err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return rawConfig{}, fmt.Errorf("read config file: %w", err)
		}
		// Strip a leading UTF-8 BOM (Windows editors/PowerShell writers add
		// one) or json.Unmarshal fails with "invalid character '\ufeff'".
		// Every other file reader in the package (parseDotenv) already
		// strips it; this was the missed case (B3).
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		if err := json.Unmarshal(data, &cfg); err != nil {
			return rawConfig{}, fmt.Errorf("parse config file: %w", err)
		}
	}

	return cfg, nil
}

// applyDotenv overlays KEY=VALUE pairs from the resolved .env file (when
// present) onto raw, so a local .env works like the JSON config file. path
// is the resolved env file ("" = none found, from ResolveEnvFile). A
// missing file is fine; any other read error fails the load. Real
// environment variables are applied afterwards and therefore always win.
func applyDotenv(raw *rawConfig, path string) error {
	if path == "" {
		return nil
	}
	vals, err := readDotenv(path)
	if err != nil || vals == nil {
		return err
	}
	get := func(name string) string { return vals[name] }
	applyMappedValues(raw, get)
	return nil
}

// applyMappedValues overlays KEY=VALUE pairs from get onto raw. It is the
// single key list shared by applyDotenv (the .env file tier) and
// applySettingsOverlay (the DB overlay tier, ADR-0019), so every key the
// loader parses is overlay-addressable by construction — a new knob lands
// here once and both tiers learn it (pinned by
// TestCatalogCoversApplyDotenvKeys on the dotenv side and
// TestOverlayCoversCatalog on the overlay side).
func applyMappedValues(raw *rawConfig, get func(string) string) {
	overrideStringFrom(&raw.ListenAddr, get, "LISTEN_ADDR")
	overrideStringFrom(&raw.HTTPReadTimeout, get, "HTTP_READ_TIMEOUT")
	overrideCSVFrom(&raw.APIKeys, get, "API_KEYS")
	overrideStringFrom(&raw.AdminToken, get, "ADMIN_TOKEN")
	overrideBoolFrom(&raw.DevToolsEnabled, get, "DEVTOOLS_ENABLED")
	overrideStringFrom(&raw.LogFile, get, "LOG_FILE")
	overrideStringFrom(&raw.LogLevel, get, "LOG_LEVEL")
	overrideStringFrom(&raw.LogFormat, get, "LOG_FORMAT")
	overrideBoolFrom(&raw.LogAccess, get, "LOG_ACCESS")
	overrideStringFrom((*string)(&raw.ModelsAllow), get, "MODELS_ALLOW")
	overrideStringFrom(&raw.CORSAllowedOrigin, get, "CORS_ALLOWED_ORIGIN")
	overrideFloatFrom(&raw.RateLimitPerIP, get, "RATE_LIMIT_PER_IP")
	overrideIntFrom(&raw.RateLimitBurst, get, "RATE_LIMIT_BURST")
	overrideBoolFrom(&raw.DashboardEnabled, get, "DASHBOARD_ENABLED")
	overrideBoolFrom(&raw.DashboardRequireLogin, get, "DASHBOARD_REQUIRE_LOGIN")
	// Convert feature-translation modes, mirroring Load.
	overrideStringFrom(&raw.CompressPrompt, get, "COMPRESS_PROMPT")
	overrideStringFrom(&raw.CacheControlInjection, get, "CACHE_CONTROL_INJECTION")
	overrideStringFrom(&raw.ReasoningInContent, get, "REASONING_IN_CONTENT")
}

// override applies envName from get to target through parse. An unset or
// unparseable value leaves the file/default value untouched, so a single
// generic helper replaces the five typed override methods.
func override[T any](target *T, get func(string) string, envName string, parse func(string) (T, bool)) {
	if value := strings.TrimSpace(get(envName)); value != "" {
		if parsed, ok := parse(value); ok {
			*target = parsed
		}
	}
}

// parseString returns the trimmed value unchanged (used by overrideString).
func parseString(s string) (string, bool) { return s, true }

// parseBool accepts "1"/"true"/"yes"/"on" and "0"/"false"/"no"/"off".
func parseBool(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}

// parseCSV splits a comma-separated value via splitList.
func parseCSV(s string) ([]string, bool) { return splitList(s), true }

// parseIntPtr parses an int; blank or unparseable values yield ok=false.
func parseIntPtr(s string) (*int, bool) {
	if parsed, err := strconv.Atoi(s); err == nil {
		return &parsed, true
	}
	return nil, false
}

// parseFloatPtr parses a float64; blank or unparseable values yield ok=false.
func parseFloatPtr(s string) (*float64, bool) {
	if parsed, err := strconv.ParseFloat(s, 64); err == nil {
		return &parsed, true
	}
	return nil, false
}

// parseDuration parses one duration knob, naming it in the error.
func parseDuration(raw, name string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", name, err)
	}
	return d, nil
}

// parseCompressPrompt reports whether optional prompt & context compression
// is enabled (COMPRESS_PROMPT=true, default off), matching the convert
// package's historical env semantics.
func parseCompressPrompt(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// parseCacheControlInjection reports whether DeepSeek prompt-cache
// cache_control injection is enabled (CACHE_CONTROL_INJECTION, default on;
// false disables), matching the convert package's default-on semantics.
func parseCacheControlInjection(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "0", "false", "off", "no", "disabled":
		return false
	}
	return true
}

// parseReasoningInContent returns the think-tag label used to fold reasoning
// into message content (REASONING_IN_CONTENT, default "" = off); an explicit
// tag word ("thinking") is returned verbatim, lowercased.
func parseReasoningInContent(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	switch v {
	case "", "0", "false", "off", "no", "disabled":
		return ""
	case "1", "true", "yes", "on":
		return "think"
	}
	return v
}

// overrideString sets target from a string env var.
func overrideString(target *string, envName string) {
	override(target, os.Getenv, envName, parseString)
}

func overrideStringFrom(target *string, get func(string) string, envName string) {
	override(target, get, envName, parseString)
}

// overrideCSV sets target from a comma-separated env var.
func overrideCSV(target *[]string, envName string) {
	override(target, os.Getenv, envName, parseCSV)
}

func overrideCSVFrom(target *[]string, get func(string) string, envName string) {
	override(target, get, envName, parseCSV)
}

// overrideBool sets target from bool env vars; unset or
// unrecognized values leave the file/default value untouched.
func overrideBool(target *bool, envName string) {
	override(target, os.Getenv, envName, parseBool)
}

func overrideBoolFrom(target *bool, get func(string) string, envName string) {
	override(target, get, envName, parseBool)
}

// overrideInt sets target from int env vars; unset or
// unparseable values leave the file/default value untouched.
func overrideInt(target **int, envName string) {
	override(target, os.Getenv, envName, parseIntPtr)
}

func overrideIntFrom(target **int, get func(string) string, envName string) {
	override(target, get, envName, parseIntPtr)
}

// overrideFloat sets target from RATE_LIMIT_PER_IP-style env vars; unset or
// unparseable values leave the file/default value untouched.
func overrideFloat(target **float64, envName string) {
	override(target, os.Getenv, envName, parseFloatPtr)
}

func overrideFloatFrom(target **float64, get func(string) string, envName string) {
	override(target, get, envName, parseFloatPtr)
}
