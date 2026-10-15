package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDotenv(t *testing.T) {
	clearEnv(t) // chdirs to a fresh temp dir; .env is written relative to it

	content := strings.Join([]string{
		"# comment",
		"",
		`LISTEN_ADDR=":9999"`,
		"LOG_LEVEL=debug",
		"MODELS_ALLOW=deepseek/deepseek-v4-flash,z-ai/glm-5.2",
		"LOG_ACCESS=false",
	}, "\n")
	if err := os.WriteFile(".env", []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != ":9999" {
		t.Errorf("ListenAddr = %q, want :9999 (quoted value from .env)", cfg.ListenAddr)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug", cfg.LogLevel)
	}
	if cfg.ModelsAllow == nil || len(cfg.ModelsAllow) != 2 {
		t.Errorf("ModelsAllow = %v, want 2 entries from .env", cfg.ModelsAllow)
	}
	if cfg.LogAccess {
		t.Error("LogAccess = true, want false")
	}
}

func TestDotenvStripsBOM(t *testing.T) {
	clearEnv(t)

	// A UTF-8 BOM on the first line would corrupt the first key into
	// "\ufeffAPI_KEYS" and the keys would silently drop out; PowerShell
	// writers with a UTF-8-with-BOM default produce this shape.
	if err := os.WriteFile(".env", []byte("\xef\xbb\xbfAPI_KEYS=k-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.APIKeys; len(got) != 1 || got[0] != "k-1" {
		t.Errorf("APIKeys = %v, want [k-1] (BOM must not corrupt the first key)", got)
	}
}

func TestDotenvEnvWins(t *testing.T) {
	clearEnv(t)

	if err := os.WriteFile(".env", []byte("LOG_LEVEL=info\nLISTEN_ADDR=:1111\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOG_LEVEL", "warn")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn (env beats .env)", cfg.LogLevel)
	}
	if cfg.ListenAddr != ":1111" {
		t.Errorf("ListenAddr = %q, want :1111 (from .env, env does not set it)", cfg.ListenAddr)
	}
}

func TestDotenvJSONWins(t *testing.T) {
	clearEnv(t)

	if err := os.WriteFile(".env", []byte("LOG_LEVEL=info\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("cfg.json", []byte(`{"LOG_LEVEL":"warn"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// .env is an environment file: it wins over the JSON config, matching
	// the README rule "environment overrides the JSON config file".
	cfg, err := Load("cfg.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info (.env beats JSON)", cfg.LogLevel)
	}
}

func TestDotenvMissingIsFine(t *testing.T) {
	clearEnv(t)
	t.Setenv("MODELS_ALLOW", "deepseek/deepseek-v4-flash")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := []string{"deepseek/deepseek-v4-flash"}; !equalStrings(cfg.ModelsAllow, want) {
		t.Errorf("ModelsAllow = %v, want %v", cfg.ModelsAllow, want)
	}
}

// TestDotenvCRLF verifies a CRLF .env file (the line-ending default on
// Windows editors) parses cleanly: \r is trimmed along with surrounding
// whitespace on every line.
func TestDotenvCRLF(t *testing.T) {
	clearEnv(t)

	if err := os.WriteFile(".env", []byte("LOG_LEVEL=warn\r\nLISTEN_ADDR=:1111\r\nCORS_ALLOWED_ORIGIN=https://a.example.com\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load (CRLF .env): %v", err)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn (CRLF must not corrupt keys/values)", cfg.LogLevel)
	}
	if cfg.ListenAddr != ":1111" {
		t.Errorf("ListenAddr = %q, want :1111", cfg.ListenAddr)
	}
	if cfg.CORSAllowedOrigin != "https://a.example.com" {
		t.Errorf("CORSAllowedOrigin = %q, want https://a.example.com", cfg.CORSAllowedOrigin)
	}
}

// TestDotenvDuplicateKeyLastWins verifies the sequential-override semantics
// of parseDotenv: when the same KEY appears twice, the LAST value wins.
func TestDotenvDuplicateKeyLastWins(t *testing.T) {
	clearEnv(t)

	if err := os.WriteFile(".env", []byte("LISTEN_ADDR=:1111\nLISTEN_ADDR=:2222\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != ":2222" {
		t.Errorf("ListenAddr = %q, want :2222 (duplicate key: last wins)", cfg.ListenAddr)
	}
}

// TestDotenvAsDirectoryFails verifies a ./.env path that is a directory (or
// otherwise unreadable with a non-NotExist error) fails the Load instead of
// being silently treated as absent.
func TestDotenvAsDirectoryFails(t *testing.T) {
	clearEnv(t)
	if err := os.Mkdir(".env", 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(""); err == nil {
		t.Fatal("Load with .env as a directory succeeded, want error")
		return
	}
}

// TestDotenvFullKeySet verifies every env-overridable key also lands in cfg
// when set in ./.env.
func TestDotenvFullKeySet(t *testing.T) {
	clearEnv(t)

	content := strings.Join([]string{
		"RATE_LIMIT_PER_IP=2.5",
		"RATE_LIMIT_BURST=10",
		"MODELS_ALLOW=deepseek/deepseek-v4-flash,z-ai/glm-5.2",
		"CORS_ALLOWED_ORIGIN=https://dashboard.example.com",
		"DASHBOARD_REQUIRE_LOGIN=false",
		"COMPRESS_PROMPT=true",
		"REASONING_IN_CONTENT=thinking",
		"HTTP_READ_TIMEOUT=90s",
	}, "\n")
	if err := os.WriteFile(".env", []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RateLimitPerIP != 2.5 {
		t.Errorf("RateLimitPerIP = %v, want 2.5 (from .env)", cfg.RateLimitPerIP)
	}
	if cfg.RateLimitBurst != 10 {
		t.Errorf("RateLimitBurst = %d, want 10 (from .env)", cfg.RateLimitBurst)
	}
	if want := []string{"deepseek/deepseek-v4-flash", "z-ai/glm-5.2"}; !equalStrings(cfg.ModelsAllow, want) {
		t.Errorf("ModelsAllow = %v, want %v (from .env)", cfg.ModelsAllow, want)
	}
	if cfg.CORSAllowedOrigin != "https://dashboard.example.com" {
		t.Errorf("CORSAllowedOrigin = %q, want https://dashboard.example.com (from .env)", cfg.CORSAllowedOrigin)
	}
	if cfg.DashboardRequireLogin {
		t.Error("DashboardRequireLogin = true, want false (from .env)")
	}
	if !cfg.CompressPrompt {
		t.Error("CompressPrompt = false, want true (from .env)")
	}
	if cfg.ReasoningInContent != "thinking" {
		t.Errorf("ReasoningInContent = %q, want thinking (from .env)", cfg.ReasoningInContent)
	}
	if cfg.HTTPReadTimeout != 90*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want 90s (from .env)", cfg.HTTPReadTimeout)
	}
}

// TestDotenvFullKeySetEnvWins verifies the real environment still beats the
// .env file for the loader-mirrored keys.
func TestDotenvFullKeySetEnvWins(t *testing.T) {
	clearEnv(t)

	if err := os.WriteFile(".env", []byte("RATE_LIMIT_BURST=2\nCORS_ALLOWED_ORIGIN=https://dotenv.example.com\nDASHBOARD_REQUIRE_LOGIN=false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RATE_LIMIT_BURST", "5")
	t.Setenv("CORS_ALLOWED_ORIGIN", "https://env.example.com")
	t.Setenv("DASHBOARD_REQUIRE_LOGIN", "true")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RateLimitBurst != 5 {
		t.Errorf("RateLimitBurst = %d, want 5 (env wins)", cfg.RateLimitBurst)
	}
	if cfg.CORSAllowedOrigin != "https://env.example.com" {
		t.Errorf("CORSAllowedOrigin = %q, want https://env.example.com (env wins)", cfg.CORSAllowedOrigin)
	}
	if !cfg.DashboardRequireLogin {
		t.Error("DashboardRequireLogin = false, want true (env wins)")
	}
}

func TestReadDotenvQuotingAndComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	content := strings.Join([]string{
		`KEY=value # inline comment`,
		`QUOTED="a b # kept"`,
		`PAIR='single quoted'`,
		`TRAILING="a b" # comment`,
		`UNMATCHED="stray`,
		`EMPTY=""`,
		`RAW=a"b`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := readDotenv(path)
	if err != nil {
		t.Fatalf("readDotenv: %v", err)
	}
	want := map[string]string{
		"KEY":       "value",
		"QUOTED":    "a b # kept",
		"PAIR":      "single quoted",
		"TRAILING":  "a b",
		"UNMATCHED": `"stray`,
		"EMPTY":     "",
		"RAW":       `a"b`,
	}
	for k, wantVal := range want {
		if got[k] != wantVal {
			t.Errorf("readDotenv[%q] = %q, want %q", k, got[k], wantVal)
		}
	}
	if len(got) != len(want) {
		t.Errorf("readDotenv returned %d keys, want %d", len(got), len(want))
	}
}

func TestEnvOnly(t *testing.T) {
	clearEnv(t)
	t.Setenv("CORS_ALLOWED_ORIGIN", "https://env.example.com")
	t.Setenv("HTTP_READ_TIMEOUT", "45s")
	t.Setenv("DEVTOOLS_ENABLED", "on")
	t.Setenv("DASHBOARD_ENABLED", "false")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CORSAllowedOrigin != "https://env.example.com" {
		t.Errorf("CORSAllowedOrigin = %q", cfg.CORSAllowedOrigin)
	}
	if cfg.HTTPReadTimeout != 45*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want 45s", cfg.HTTPReadTimeout)
	}
	if !cfg.DevToolsEnabled {
		t.Error("DevToolsEnabled = false, want true (on)")
	}
	if cfg.DashboardEnabled {
		t.Error("DashboardEnabled = true, want false")
	}
}

// TestCORSAllowedOrigin pins the CORS_ALLOWED_ORIGIN env parsing: the env
// value (or a JSON/.env value) overrides the "*" default, and a whitespace-
// only value is skipped (overrideStringFrom convention) so the "*" default
// stays — an empty/whitespace .env line cannot disable CORS.
func TestCORSAllowedOrigin(t *testing.T) {
	clearEnv(t)
	t.Setenv("CORS_ALLOWED_ORIGIN", "https://app.example.com")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CORSAllowedOrigin != "https://app.example.com" {
		t.Errorf("CORSAllowedOrigin = %q, want env override", cfg.CORSAllowedOrigin)
	}

	clearEnv(t)
	t.Setenv("CORS_ALLOWED_ORIGIN", "   ")
	cfg, err = Load("")
	if err != nil {
		t.Fatalf("Load(blank): %v", err)
	}
	if cfg.CORSAllowedOrigin != "*" {
		t.Errorf("CORSAllowedOrigin = %q, want retained default %q (whitespace-only env is skipped)", cfg.CORSAllowedOrigin, "*")
	}
}

// TestDeletedCapsIgnored proves the superseded caps stay gone from the knob
// chain: env, JSON file, and .env values for deleted keys do not fail the
// load and leave no overlay-driven state.
func TestDeletedCapsIgnored(t *testing.T) {
	clearEnv(t)
	for _, k := range []string{"MAX_MESSAGES_PER_DAY", "MAX_REQUESTS_PER_DAY", "MAX_REQUESTS_PER_MINUTE", "MAX_SPEND_PER_DAY", "BRIDGE_DAILY_LIMIT"} {
		t.Setenv(k, "7")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"MAX_MESSAGES_PER_DAY": 3, "MAX_REQUESTS_PER_DAY": 42}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("Load with deleted keys = %v, want nil (ignored)", err)
	}
	if err := os.WriteFile(".env", []byte("MAX_MESSAGES_PER_DAY=9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(""); err != nil {
		t.Fatalf("Load (.env deleted key) = %v, want nil (ignored)", err)
	}
}

func TestRateLimitConfig(t *testing.T) {
	clearEnv(t)

	// Default is disabled (0, 0)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.RateLimitPerIP != 0 || cfg.RateLimitBurst != 0 {
		t.Errorf("default RateLimit = (%v, %v), want (0, 0)", cfg.RateLimitPerIP, cfg.RateLimitBurst)
	}

	// Override via environment variables
	t.Setenv("RATE_LIMIT_PER_IP", "25.5")
	t.Setenv("RATE_LIMIT_BURST", "50")
	cfg, err = Load("")
	if err != nil {
		t.Fatalf("Load with env: %v", err)
	}
	if cfg.RateLimitPerIP != 25.5 || cfg.RateLimitBurst != 50 {
		t.Errorf("RateLimit from env = (%v, %v), want (25.5, 50)", cfg.RateLimitPerIP, cfg.RateLimitBurst)
	}
}

// TestExcisedKeysTolerated pins the excise contract: saved values for the
// removed pooled/upstream keys and the older fallback/log-surface keys are
// tolerated as unknown keys — the load succeeds and the values are ignored
// (hardcoded behavior applies).
func TestExcisedKeysTolerated(t *testing.T) {
	clearEnv(t)
	t.Setenv("MODEL_ALIASES", "gpt-4o:deepseek/deepseek-v4-flash")
	t.Setenv("FALLBACK_AFTER_MS", "2500")
	t.Setenv("FALLBACK_MODEL", "a=b")
	t.Setenv("QUOTA_FALLBACK_MODELS", "a=b")
	t.Setenv("CHAT_AUTO_RETRY", "true")
	t.Setenv("ADOPT_CLI_SESSION", "true")
	t.Setenv("WAITING_ROOM_CHAIN", "true")
	t.Setenv("LOG_RING_SIZE", "2000")
	t.Setenv("LOG_CONSOLE_WINDOW", "15m")
	t.Setenv("LOG_TABLE_RETENTION", "48h")
	// The pool/upstream knob set died with the vendor: saved values must
	// load cleanly as unknown keys, never fail the boot.
	t.Setenv("AUTH_TOKENS", "legacy-token")
	t.Setenv("SAFE_MODE", "false")
	t.Setenv("COST_MODE", "free")
	t.Setenv("PIN_MODEL", "0:z-ai/glm-5.2")
	t.Setenv("QUEUE_WAIT", "45s")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load with excised keys set: %v", err)
	}
	if cfg.LogLevel != "" {
		t.Errorf("LogLevel = %q, want the empty default (excised keys change nothing)", cfg.LogLevel)
	}
}

// TestHTTPReadTimeoutEnv pins the HTTP server read timeout:
// defaults to 60s and is raisable via env (far-away clients uploading
// large bodies); 0 disables it, negatives reject the load.
func TestHTTPReadTimeoutEnv(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPReadTimeout != 60*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want 60s default", cfg.HTTPReadTimeout)
	}

	t.Setenv("HTTP_READ_TIMEOUT", "3m")
	cfg, err = Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPReadTimeout != 3*time.Minute {
		t.Errorf("HTTPReadTimeout = %v, want 3m", cfg.HTTPReadTimeout)
	}

	t.Setenv("HTTP_READ_TIMEOUT", "0")
	cfg, err = Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPReadTimeout != 0 {
		t.Errorf("HTTPReadTimeout = %v, want 0 (disabled)", cfg.HTTPReadTimeout)
	}

	t.Setenv("HTTP_READ_TIMEOUT", "-5s")
	if _, err = Load(""); err == nil {
		t.Error("Load with negative HTTP_READ_TIMEOUT succeeded, want error")
	}
}
