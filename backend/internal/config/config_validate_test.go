package config

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	clearEnv(t)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.ListenAddr != "127.0.0.1:3457" {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, "127.0.0.1:3457")
	}
	if cfg.HTTPReadTimeout != 60*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want 60s", cfg.HTTPReadTimeout)
	}
	if cfg.CORSAllowedOrigin != "*" {
		t.Errorf("CORSAllowedOrigin = %q, want %q (default)", cfg.CORSAllowedOrigin, "*")
	}
	if cfg.LogFile != "" {
		t.Errorf("LogFile = %q, want empty", cfg.LogFile)
	}
	if cfg.LogLevel != "" {
		t.Errorf("LogLevel = %q, want empty", cfg.LogLevel)
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want text", cfg.LogFormat)
	}
	if !cfg.LogAccess {
		t.Error("LogAccess = false, want true (default)")
	}
	if !cfg.DashboardEnabled {
		t.Error("DashboardEnabled = false, want true (default)")
	}
	if !cfg.DashboardRequireLogin {
		t.Error("DashboardRequireLogin = false, want true (default)")
	}
	if cfg.DevToolsEnabled {
		t.Error("DevToolsEnabled = true, want false (default)")
	}
	if cfg.RateLimitPerIP != 0 || cfg.RateLimitBurst != 0 {
		t.Errorf("RateLimit = (%v, %v), want (0, 0) (disabled by default)", cfg.RateLimitPerIP, cfg.RateLimitBurst)
	}
	if len(cfg.ModelsAllow) != 0 {
		t.Errorf("ModelsAllow = %v, want empty (no restriction)", cfg.ModelsAllow)
	}
	if cfg.CompressPrompt {
		t.Error("CompressPrompt = true, want false (default)")
	}
	if !cfg.CacheControlInjection {
		t.Error("CacheControlInjection = false, want true (default on)")
	}
	if cfg.ReasoningInContent != "" {
		t.Errorf("ReasoningInContent = %q, want empty (off)", cfg.ReasoningInContent)
	}
}

func TestValidationFixSuggestions(t *testing.T) {
	t.Run("ListenAddr missing colon", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("LISTEN_ADDR", "3457")
		_, err := Load("")
		if err == nil || !strings.Contains(err.Error(), "missing port separator ':'") {
			t.Errorf("expected missing port separator error, got: %v", err)
		}
	})
}

func TestValidate(t *testing.T) {
	good := Config{
		ListenAddr: "127.0.0.1:3457",
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("good config Validate: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"empty listen addr", func(c *Config) { c.ListenAddr = "" }},
		{"missing colon", func(c *Config) { c.ListenAddr = "3457" }},
		{"invalid listen port non-int", func(c *Config) { c.ListenAddr = "127.0.0.1:abc" }},
		{"invalid listen port overflow", func(c *Config) { c.ListenAddr = "127.0.0.1:99999" }},
		{"invalid listen port zero", func(c *Config) { c.ListenAddr = "127.0.0.1:0" }},
		{"negative http read timeout", func(c *Config) { c.HTTPReadTimeout = -time.Second }},
		{"negative rate limit per ip", func(c *Config) { c.RateLimitPerIP = -1 }},
		{"NaN rate limit per ip", func(c *Config) { c.RateLimitPerIP = math.NaN() }},
		{"infinite rate limit per ip", func(c *Config) { c.RateLimitPerIP = math.Inf(1) }},
		{"negative rate limit burst", func(c *Config) { c.RateLimitBurst = -1 }},
		{"bad log level", func(c *Config) { c.LogLevel = "verbose" }},
		{"bad log format", func(c *Config) { c.LogFormat = "xml" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := good
			tt.mutate(&c)
			if err := c.Validate(); err == nil {
				t.Error("Validate succeeded, want error")
			}
		})
	}

	// Zero-tolerant values accepted on a direct Config (Load defaults the
	// unset forms; these are the explicit-disable shapes).
	c := good
	c.HTTPReadTimeout = 0
	c.RateLimitPerIP = 0
	c.RateLimitBurst = 0
	c.LogLevel = ""
	c.LogFormat = ""
	if err := c.Validate(); err != nil {
		t.Errorf("Validate(zero-tolerant) = %v, want nil", err)
	}
}

// TestValidateListenAddr verifies rejection of invalid listen addresses and acceptance of valid ones.
func TestValidateListenAddr(t *testing.T) {
	good := Config{
		ListenAddr: "127.0.0.1:3457",
	}

	for _, addr := range []string{"127.0.0.1:3457", ":3457", "0.0.0.0:8080", "[::1]:3457", "localhost:1", "127.0.0.1:65535"} {
		c := good
		c.ListenAddr = addr
		if err := c.Validate(); err != nil {
			t.Errorf("Validate(ListenAddr=%q) = %v, want nil", addr, err)
		}
	}

	for _, bad := range []string{
		"127.0.0.1:abc",
		"127.0.0.1:99999",
		"127.0.0.1:0",
		"127.0.0.1:-1",
		"127.0.0.1:",
		"3457",
		"",
	} {
		c := good
		c.ListenAddr = bad
		if err := c.Validate(); err == nil {
			t.Errorf("Validate(ListenAddr=%q) succeeded, want error", bad)
		}
	}
}

func TestBadDuration(t *testing.T) {
	clearEnv(t)
	t.Setenv("HTTP_READ_TIMEOUT", "soon")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "HTTP_READ_TIMEOUT") {
		t.Fatalf("Load with bad duration: err = %v, want parse error mentioning HTTP_READ_TIMEOUT", err)
		return
	}
}

func TestLogLevel(t *testing.T) {
	clearEnv(t)

	// default: empty when unset
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (default): %v", err)
	} else if cfg.LogLevel != "" {
		t.Errorf("LogLevel = %q, want empty by default", cfg.LogLevel)
	}

	// env source
	t.Setenv("LOG_LEVEL", "debug")
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (env debug): %v", err)
	} else if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug", cfg.LogLevel)
	}

	// trace is accepted (case-insensitive), matching telemetry.ParseLevel
	t.Setenv("LOG_LEVEL", "trace")
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (env trace): %v", err)
	} else if cfg.LogLevel != "trace" {
		t.Errorf("LogLevel = %q, want trace", cfg.LogLevel)
	}

	// invalid level fails validation
	t.Setenv("LOG_LEVEL", "bogus")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "LOG_LEVEL") {
		t.Fatalf("Load (invalid level): err = %v, want error mentioning LOG_LEVEL", err)
		return
	}
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "debug, info, warn, error, trace") {
		t.Fatalf("Load (invalid level): err = %v, want error listing trace", err)
		return
	}

	// .env source
	t.Setenv("LOG_LEVEL", "")
	if err := os.WriteFile(".env", []byte("LOG_LEVEL=warn\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (.env): %v", err)
	} else if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn (from .env)", cfg.LogLevel)
	}
}

func TestLogFormat(t *testing.T) {
	clearEnv(t)

	// default: "text" when unset (the historic output shape)
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (default): %v", err)
	} else if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want text by default", cfg.LogFormat)
	}

	// env source
	t.Setenv("LOG_FORMAT", "json")
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (env json): %v", err)
	} else if cfg.LogFormat != "json" {
		t.Errorf("LogFormat = %q, want json", cfg.LogFormat)
	}

	// explicit empty resets to the default
	t.Setenv("LOG_FORMAT", "")
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (empty format): %v", err)
	} else if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want text for empty value", cfg.LogFormat)
	}

	// invalid format fails validation
	t.Setenv("LOG_FORMAT", "xml")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "LOG_FORMAT") {
		t.Fatalf("Load (invalid format): err = %v, want error mentioning LOG_FORMAT", err)
		return
	}

	// JSON file source (weakest): env wins over it
	t.Setenv("LOG_FORMAT", "text")
	json := `{"LOG_FORMAT":"json"}`
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(path); err != nil {
		t.Fatalf("Load (json file): %v", err)
	} else if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want text (env beats JSON file)", cfg.LogFormat)
	}
	t.Setenv("LOG_FORMAT", "")
	if cfg, err := Load(path); err != nil {
		t.Fatalf("Load (json file, no env): %v", err)
	} else if cfg.LogFormat != "json" {
		t.Errorf("LogFormat = %q, want json from JSON file", cfg.LogFormat)
	}
}

// TestLogAccess pins T17: LOG_ACCESS defaults to true, an empty .env line
// keeps it enabled (the access gate must never flip off from an unset or
// blank value), and only an explicit false disables the access lines.
func TestLogAccess(t *testing.T) {
	clearEnv(t)

	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (default): %v", err)
	} else if !cfg.LogAccess {
		t.Error("LogAccess = false by default, want true")
	}

	// env source: explicit false disables.
	t.Setenv("LOG_ACCESS", "false")
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (env false): %v", err)
	} else if cfg.LogAccess {
		t.Error("LogAccess = true for LOG_ACCESS=false, want false")
	}

	// Explicit true re-enables.
	t.Setenv("LOG_ACCESS", "true")
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (env true): %v", err)
	} else if !cfg.LogAccess {
		t.Error("LogAccess = false for LOG_ACCESS=true, want true")
	}

	// An empty .env line must not disable access logging: the empty value
	// leaves the default (true) untouched.
	t.Setenv("LOG_ACCESS", "")
	if err := os.WriteFile(".env", []byte("LOG_ACCESS=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (empty .env line): %v", err)
	} else if !cfg.LogAccess {
		t.Error("LogAccess = false for an empty LOG_ACCESS=.env line, want true")
	}

	// The .env source: LOG_ACCESS=false in .env disables (env wins).
	t.Setenv("LOG_ACCESS", "")
	if err := os.WriteFile(".env", []byte("LOG_ACCESS=false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(""); err != nil {
		t.Fatalf("Load (.env false): %v", err)
	} else if cfg.LogAccess {
		t.Error("LogAccess = true for .env LOG_ACCESS=false, want false")
	}
}
