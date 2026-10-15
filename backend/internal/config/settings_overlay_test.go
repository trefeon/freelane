package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSettingsOverlayPrecedence pins ADR-0019 precedence on one live knob
// (LOG_LEVEL, default "debug"): file < db overlay < process env.
func TestSettingsOverlayPrecedence(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("LOG_LEVEL=warn\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// File only.
	cfg, err := LoadOpts("", LoadOptions{})
	if err != nil {
		t.Fatalf("LoadOpts: %v", err)
	}
	if cfg.LogLevel != "warn" {
		t.Fatalf("file-only LogLevel = %q, want warn", cfg.LogLevel)
	}

	// DB overlay beats the file.
	cfg, err = LoadOpts("", LoadOptions{Overlay: map[string]string{"LOG_LEVEL": "debug"}})
	if err != nil {
		t.Fatalf("LoadOpts overlay: %v", err)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("overlay LogLevel = %q, want debug", cfg.LogLevel)
	}

	// Explicit process env beats the overlay.
	t.Setenv("LOG_LEVEL", "error")
	cfg, err = LoadOpts("", LoadOptions{Overlay: map[string]string{"LOG_LEVEL": "debug"}})
	if err != nil {
		t.Fatalf("LoadOpts env-wins: %v", err)
	}
	if cfg.LogLevel != "error" {
		t.Fatalf("env LogLevel = %q, want error", cfg.LogLevel)
	}
}

// TestSettingsOverlayIntBool pins typed overlay parsing (int + bool knobs).
func TestSettingsOverlayIntBool(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	cfg, err := LoadOpts("", LoadOptions{Overlay: map[string]string{
		"RATE_LIMIT_BURST":        "7",
		"DASHBOARD_REQUIRE_LOGIN": "false",
	}})
	if err != nil {
		t.Fatalf("LoadOpts: %v", err)
	}
	if cfg.RateLimitBurst != 7 {
		t.Errorf("RateLimitBurst = %d, want 7", cfg.RateLimitBurst)
	}
	if cfg.DashboardRequireLogin {
		t.Error("DashboardRequireLogin = true, want false (overlay)")
	}
}

// TestSettingsOverlaySecretsApply: since the env-to-DB migration every
// catalog key is overlay-addressable, secrets included (the DB file holds
// them at mode 0600) — a migrated row takes effect when the environment
// leaves the key unset. Fake values only, never real credentials.
func TestSettingsOverlaySecretsApply(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	cfg, err := LoadOpts("", LoadOptions{Overlay: map[string]string{
		"ADMIN_TOKEN":       "fb-test-fake-admin-1",
		"API_KEYS":          "fb-test-fake-client-1",
		"DEVTOOLS_ENABLED":  "true",
		"RATE_LIMIT_PER_IP": "2.5",
	}})
	if err != nil {
		t.Fatalf("LoadOpts: %v", err)
	}
	if cfg.AdminToken != "fb-test-fake-admin-1" {
		t.Error("overlay ADMIN_TOKEN did not apply")
	}
	if len(cfg.APIKeys) != 1 || cfg.APIKeys[0] != "fb-test-fake-client-1" {
		t.Errorf("overlay API_KEYS did not apply: %v", cfg.APIKeys)
	}
	if !cfg.DevToolsEnabled {
		t.Error("DevToolsEnabled = false, want true (allowed overlay must still apply)")
	}
	if cfg.RateLimitPerIP != 2.5 {
		t.Errorf("overlay RATE_LIMIT_PER_IP = %v, want 2.5", cfg.RateLimitPerIP)
	}
}

// TestSettingsOverlaySecretsEnvWins: explicit process env still beats a
// migrated DB row for every formerly-blocked key — precedence never silently
// changes for existing users.
func TestSettingsOverlaySecretsEnvWins(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_TOKEN", "fb-test-fake-env-admin-1")
	t.Setenv("API_KEYS", "fb-test-fake-env-client-1")
	cfg, err := LoadOpts("", LoadOptions{Overlay: map[string]string{
		"ADMIN_TOKEN": "fb-test-fake-db-admin-1",
		"API_KEYS":    "fb-test-fake-db-client-1",
	}})
	if err != nil {
		t.Fatalf("LoadOpts env-wins: %v", err)
	}
	if cfg.AdminToken != "fb-test-fake-env-admin-1" {
		t.Error("ADMIN_TOKEN lost to the overlay, want env to win")
	}
	if len(cfg.APIKeys) != 1 || cfg.APIKeys[0] != "fb-test-fake-env-client-1" {
		t.Errorf("API_KEYS = %v, want the env value", cfg.APIKeys)
	}
}

// TestOverlayCoversCatalog: every non-blocked catalog key must be
// overlay-addressable (applyMappedValues is the single shared key list, so
// this guards the filter in applySettingsOverlay, not the list itself).
// The env-only keys (SettingsBlockedKeys) are skipped by that filter.
func TestOverlayCoversCatalog(t *testing.T) {
	for _, def := range Catalog() {
		if IsSettingsBlocked(def.Key) {
			continue
		}
		raw := defaultRawConfig()
		get := func(name string) string {
			if name == def.Key {
				return "true"
			}
			return ""
		}
		// Must not panic on any catalog key; filter membership is
		// asserted via OverlayFromRows below.
		applyMappedValues(&raw, get)
	}
	rows := map[string]string{"config:LOG_LEVEL": "debug", "theme": "dark"}
	ov := OverlayFromRows(rows)
	if ov["LOG_LEVEL"] != "debug" {
		t.Errorf("OverlayFromRows dropped config:LOG_LEVEL: %v", ov)
	}
	if _, ok := ov["THEME"]; ok {
		t.Errorf("OverlayFromRows kept non-config row: %v", ov)
	}
	blocked := OverlayFromRows(map[string]string{"config:LOG_FILE": "proxy.log"})
	if _, ok := blocked["LOG_FILE"]; ok {
		t.Errorf("OverlayFromRows kept blocked LOG_FILE: %v", blocked)
	}
	unknown := OverlayFromRows(map[string]string{"config:NOPE_NOT_A_KEY": "x"})
	if len(unknown) != 0 {
		t.Errorf("OverlayFromRows kept unknown key: %v", unknown)
	}
}

// TestValidateSettingValue pins the POST gate: unknown keys, unparseable
// typed values, and env-only keys (SettingsBlockedKeys, even well-formed)
// reject; writable knobs accept. Secrets are storable since
// the env-to-DB migration (the DB file holds them at mode 0600); ADMIN_TOKEN
// takes the dedicated-endpoint path in the settings POST handler, but
// Validate itself accepts it so migrated rows read back.
func TestValidateSettingValue(t *testing.T) {
	for key, value := range map[string]string{
		"LOG_LEVEL":                  "debug",
		"LOG_FORMAT":                 "json",
		"RATE_LIMIT_BURST":           "30",
		"RATE_LIMIT_PER_IP":          "2.5",
		"MODELS_ALLOW":               "deepseek/deepseek-v4-flash",
		"ADMIN_TOKEN":                "fb-test-fake-admin-1",
		"API_KEYS":                   "fb-test-fake-client-1",
		"DEVTOOLS_ENABLED":           "true",
		"DASHBOARD_REQUIRE_LOGIN":    "false",
		"CORS_ALLOWED_ORIGIN":        "https://app.example.com",
		"COMPRESS_PROMPT":            "true",
		"REASONING_IN_CONTENT":       "thinking",
		"ADMIN_FORCE_SECURE_COOKIES": "true",
	} {
		if err := ValidateSettingValue(key, value); err != nil {
			t.Errorf("ValidateSettingValue(%s,%s) = %v, want nil", key, value, err)
		}
	}
	for key, value := range map[string]string{
		"NOPE_NOT_A_KEY":    "x",
		"DB_PATH":           "/tmp/x.db",
		"SAFE_MODE":         "banana", // deleted knob: unknown key now
		"RATE_LIMIT_BURST":  "lots",
		"RATE_LIMIT_PER_IP": "fast",
		"LOG_LEVEL":         "",
		"":                  "x",
		// Env-only keys (data-architecture decision) never store: the
		// settings-block gate rejects even well-formed values with an
		// env/.env pointer so POST never persists an inert row.
		"LOG_FILE":          "proxy.log",
		"HTTP_READ_TIMEOUT": "90s",
	} {
		if err := ValidateSettingValue(key, value); err == nil {
			t.Errorf("ValidateSettingValue(%q,%q) accepted, want an error", key, value)
		}
	}
	// The block message points at the environment/.env, mirroring the
	// ADMIN_FORCE_SECURE_COOKIES POST pointer.
	for _, key := range []string{"LOG_FILE", "HTTP_READ_TIMEOUT"} {
		err := ValidateSettingValue(key, "false")
		if err == nil {
			t.Errorf("ValidateSettingValue(%s) accepted, want the env-only block", key)
			continue
		}
		if !strings.Contains(err.Error(), ".env") {
			t.Errorf("ValidateSettingValue(%s) = %v, want an environment/.env pointer", key, err)
		}
	}
}

// TestValidateSettingValueLoadAgreement pins the gate/Load contract behind
// POST: for every value Load rejects, the pre-transaction gate must reject
// too — a value the gate waves through but Load refuses costs the operator
// a 400 on something the gate just blessed (or a stored row the running
// config cannot use). Where the loader fails loudly (selects,
// range-checked numbers) agreement runs both ways. Unparseable ints/floats
// are silently skipped by the override helpers (the env tier keeps its
// historic ignore), so those pin gate-side rejection only.
func TestValidateSettingValueLoadAgreement(t *testing.T) {
	clearEnv(t)
	agreeReject := map[string][]string{
		"RATE_LIMIT_BURST":  {"-1"},
		"RATE_LIMIT_PER_IP": {"-1", "NaN", "Inf"},
		"LOG_LEVEL":         {"verbose"},
		"LOG_FORMAT":        {"xml", "JSON"},
	}
	for key, values := range agreeReject {
		for _, value := range values {
			if err := ValidateSettingValue(key, value); err == nil {
				t.Errorf("gate accepted %s=%q, want rejection (Load refuses it)", key, value)
			}
			if _, err := LoadOpts("", LoadOptions{Overlay: map[string]string{key: value}}); err == nil {
				t.Errorf("Load accepted %s=%q, want rejection (the gate refuses it)", key, value)
			}
		}
	}
	// Every value here must pass BOTH, including the case-folded LOG_LEVEL
	// select.
	agreeAccept := map[string][]string{
		"RATE_LIMIT_BURST":  {"0", "30"},
		"RATE_LIMIT_PER_IP": {"0", "2.5"},
		"LOG_LEVEL":         {"debug", "DEBUG"},
		"LOG_FORMAT":        {"text", "json"},
	}
	for key, values := range agreeAccept {
		for _, value := range values {
			if err := ValidateSettingValue(key, value); err != nil {
				t.Errorf("gate rejected %s=%q: %v, want acceptance (Load takes it)", key, value, err)
			}
			if _, err := LoadOpts("", LoadOptions{Overlay: map[string]string{key: value}}); err != nil {
				t.Errorf("Load rejected %s=%q: %v, want acceptance (the gate takes it)", key, value, err)
			}
		}
	}
	// Unparseable ints/floats never reach the loader (the override helpers
	// skip them): the gate still 400s them so POST never stores a no-op.
	for key, value := range map[string]string{
		"RATE_LIMIT_BURST":  "lots",
		"RATE_LIMIT_PER_IP": "fast",
	} {
		if err := ValidateSettingValue(key, value); err == nil {
			t.Errorf("gate accepted %s=%q, want a parse rejection", key, value)
		}
	}
}

// TestSettingSources pins the per-key source tags across all four tiers.
func TestSettingSources(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("LOG_LEVEL=warn\nRATE_LIMIT_BURST=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	overlay := map[string]string{"LOG_LEVEL": "debug", "RATE_LIMIT_PER_IP": "2"}
	t.Setenv("MODELS_ALLOW", "deepseek/deepseek-v4-flash")

	sources := SettingSources("", overlay)
	if sources["LOG_LEVEL"] != "db" {
		t.Errorf("LOG_LEVEL source = %q, want db", sources["LOG_LEVEL"])
	}
	if sources["MODELS_ALLOW"] != "env" {
		t.Errorf("MODELS_ALLOW source = %q, want env", sources["MODELS_ALLOW"])
	}
	if sources["RATE_LIMIT_PER_IP"] != "db" {
		t.Errorf("RATE_LIMIT_PER_IP source = %q, want db", sources["RATE_LIMIT_PER_IP"])
	}
	if sources["DASHBOARD_ENABLED"] != "default" {
		t.Errorf("DASHBOARD_ENABLED source = %q, want default", sources["DASHBOARD_ENABLED"])
	}

	// Without overlay or env, the .env keys report file.
	sources = SettingSources("", nil)
	if sources["LOG_LEVEL"] != "file" {
		t.Errorf("LOG_LEVEL source = %q, want file", sources["LOG_LEVEL"])
	}
	if sources["RATE_LIMIT_BURST"] != "file" {
		t.Errorf("RATE_LIMIT_BURST source = %q, want file", sources["RATE_LIMIT_BURST"])
	}
}

// TestSettingSourcesJSONFile: a JSON -config key counts as the file tier.
func TestSettingSourcesJSONFile(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"LOG_LEVEL":"debug"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sources := SettingSources(path, nil)
	if sources["LOG_LEVEL"] != "file" {
		t.Errorf("LOG_LEVEL source = %q, want file (JSON)", sources["LOG_LEVEL"])
	}
	if sources["RATE_LIMIT_BURST"] != "default" {
		t.Errorf("RATE_LIMIT_BURST source = %q, want default", sources["RATE_LIMIT_BURST"])
	}
}

// TestLogAndListenKeysAreRestartOnly pins the review finding that the logger
// (LOG_LEVEL/LOG_FORMAT/LOG_FILE) and the listener socket
// (LISTEN_ADDR) are never touched by a reload: applyReloadedConfig fans out
// to cfg/rate-limiter only, so the settings POST must report
// setting_restart_only for these keys instead of claiming a live apply.
// The admin-side half of the parity (restartOnlyConfigKeys) is pinned by
// TestConfigCatalogRestartOnlyMatchesServer in the admin package.
func TestLogAndListenKeysAreRestartOnly(t *testing.T) {
	for _, key := range []string{"LOG_LEVEL", "LOG_FORMAT", "LOG_FILE", "LISTEN_ADDR"} {
		def, ok := LookupSetting(key)
		if !ok {
			t.Fatalf("LookupSetting(%s) missing from catalog", key)
		}
		if !def.RestartOnly {
			t.Errorf("%s RestartOnly = false, want true (reload never reconfigures the logger or re-binds the socket)", key)
		}
	}
}

// TestEnvOnlyKeysAreInert pins the data-architecture env-only gate for the
// two blocked keys: dropped from row dumps, ignored by the loader (defaults
// stand), and never reported as the db source tier.
func TestEnvOnlyKeysAreInert(t *testing.T) {
	envOnly := []string{"LOG_FILE", "HTTP_READ_TIMEOUT"}
	for _, key := range envOnly {
		if !IsSettingsBlocked(key) {
			t.Errorf("IsSettingsBlocked(%s) = false, want true (env-only)", key)
		}
	}
	rows := map[string]string{}
	for _, key := range envOnly {
		rows[OverlayRowKey(key)] = "false"
	}
	if ov := OverlayFromRows(rows); len(ov) != 0 {
		t.Errorf("OverlayFromRows kept blocked rows: %v", ov)
	}
	clearEnv(t)
	t.Chdir(t.TempDir())
	cfg, err := LoadOpts("", LoadOptions{Overlay: map[string]string{
		"LOG_FILE":          "proxy.log",
		"HTTP_READ_TIMEOUT": "300s",
	}})
	if err != nil {
		t.Fatalf("LoadOpts with inert overlay: %v", err)
	}
	if cfg.LogFile != "" {
		t.Errorf("LogFile = %q, want the empty default (blocked overlay ignored)", cfg.LogFile)
	}
	if cfg.HTTPReadTimeout != 60*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want the 60s default (blocked overlay ignored)", cfg.HTTPReadTimeout)
	}
	// Source tiers stay truthful: a hand-built overlay carrying blocked
	// keys never reports db.
	sources := SettingSources("", map[string]string{
		"LOG_FILE":          "proxy.log",
		"HTTP_READ_TIMEOUT": "300s",
	})
	for _, key := range envOnly {
		if sources[key] == "db" {
			t.Errorf("%s source = db for a blocked overlay row, want env/file/default", key)
		}
	}
}

// TestOverlayFromRowsDropsMalformed pins the documented contract that
// malformed rows are skipped: a non-empty value that fails
// ValidateSettingValue could never take effect (it would fail the POST
// gate), so a tampered or stale row must not poison the load. Empty values
// are kept as no-op pins instead (every override helper skips blanks).
func TestOverlayFromRowsDropsMalformed(t *testing.T) {
	ov := OverlayFromRows(map[string]string{
		"config:LOG_LEVEL":         "debug",
		"config:RATE_LIMIT_BURST":  "30",
		"config:RATE_LIMIT_PER_IP": "2.5",
		"config:NOPE_NOT_A_KEY":    "x",
		"config:LOG_FILE":          "proxy.log",
		"theme":                    "dark",
	})
	for _, key := range []string{"LOG_LEVEL", "RATE_LIMIT_BURST", "RATE_LIMIT_PER_IP"} {
		if _, ok := ov[key]; !ok {
			t.Errorf("OverlayFromRows dropped valid row %s: %v", key, ov)
		}
	}
	if len(ov) != 3 {
		t.Errorf("OverlayFromRows = %v, want exactly the 3 valid rows", ov)
	}
	malformed := OverlayFromRows(map[string]string{
		"config:LOG_LEVEL":         "bogus",
		"config:RATE_LIMIT_BURST":  "lots",
		"config:RATE_LIMIT_PER_IP": "fast",
		"config:LOG_LEVEL2":        "debug",
	})
	if len(malformed) != 0 {
		t.Errorf("OverlayFromRows kept malformed rows: %v", malformed)
	}
	pins := OverlayFromRows(map[string]string{
		"config:LOG_LEVEL": "",
	})
	if v, ok := pins["LOG_LEVEL"]; !ok || v != "" {
		t.Errorf("OverlayFromRows dropped the empty LOG_LEVEL pin: %v", pins)
	}
}

// TestSettingSourcesJSONEmptyIsDefault pins value-aware JSON attribution: an
// empty JSON value (null, "" or whitespace) leaves the default in force and
// reports "default" like an empty .env line does — never "file". Explicit
// zeros, falses, and empty arrays are real values and still report "file".
func TestSettingSourcesJSONEmptyIsDefault(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "config.json")
	body := `{"LOG_LEVEL":"","RATE_LIMIT_BURST":null,"ADMIN_TOKEN":"   ",` +
		`"RATE_LIMIT_PER_IP":"2.5","DASHBOARD_ENABLED":false,"MODELS_ALLOW":[]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sources := SettingSources(path, nil)
	for key := range map[string]bool{"LOG_LEVEL": true, "RATE_LIMIT_BURST": true, "ADMIN_TOKEN": true} {
		if sources[key] != "default" {
			t.Errorf("%s source = %q, want default (empty JSON value)", key, sources[key])
		}
	}
	for key := range map[string]bool{"RATE_LIMIT_PER_IP": true, "DASHBOARD_ENABLED": true, "MODELS_ALLOW": true} {
		if sources[key] != "file" {
			t.Errorf("%s source = %q, want file (explicit JSON value)", key, sources[key])
		}
	}
}
