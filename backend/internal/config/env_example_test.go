package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEnvExampleLoadsCleanly proves the shipped .env.example is a valid,
// loadable configuration (a fresh user copying it to .env starts without
// errors) and that every documented default lands as expected.
func TestEnvExampleLoadsCleanly(t *testing.T) {
	// Read the fixture from the repo before changing the working directory.
	data, err := os.ReadFile(filepath.Join("..", "..", "..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	// Isolate from the developer's real environment: an ambient LISTEN_ADDR
	// (etc.) outranks .env values and would break the assertions below.
	// t.Chdir also keeps the .env lookup inside the test's temp dir.
	unsetConfigEnv(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(.env.example) failed: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:3457" {
		t.Errorf("ListenAddr = %q, want loopback default", cfg.ListenAddr)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info (.env.example default)", cfg.LogLevel)
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want text (commented key keeps the default)", cfg.LogFormat)
	}
	if cfg.LogFile != "" {
		t.Errorf("LogFile = %q, want empty (stderr)", cfg.LogFile)
	}
	if !cfg.LogAccess {
		t.Error("LogAccess = false, want true (commented key keeps the default)")
	}
	if cfg.AdminToken != DefaultAdminToken {
		t.Errorf("AdminToken = %q, want the documented default", cfg.AdminToken)
	}
	if !cfg.DashboardEnabled || !cfg.DashboardRequireLogin {
		t.Error("dashboard defaults flipped; .env.example must keep them on")
	}
	if cfg.HTTPReadTimeout != 60*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want 60s default", cfg.HTTPReadTimeout)
	}
	if cfg.CORSAllowedOrigin != "*" {
		t.Errorf("CORSAllowedOrigin = %q, want * default", cfg.CORSAllowedOrigin)
	}
	if cfg.RateLimitPerIP != 0 || cfg.RateLimitBurst != 0 {
		t.Errorf("RateLimit = (%v, %v), want disabled defaults", cfg.RateLimitPerIP, cfg.RateLimitBurst)
	}
	if cfg.CompressPrompt || !cfg.CacheControlInjection || cfg.ReasoningInContent != "" {
		t.Errorf("convert defaults = (%v, %v, %q), want (false, true, \"\")",
			cfg.CompressPrompt, cfg.CacheControlInjection, cfg.ReasoningInContent)
	}
}

// TestEnvVariantsLoadCleanly proves the other two shipped env files are
// valid, loadable configurations too: a user copying either verbatim starts
// without errors, and the active lines land as documented.
func TestEnvVariantsLoadCleanly(t *testing.T) {
	for _, name := range []string{".env.full-example", ".env.minimal"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", name))
			if err != nil {
				t.Fatal(err)
			}
			unsetConfigEnv(t)
			t.Chdir(t.TempDir())
			if err := os.WriteFile(".env", data, 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load("")
			if err != nil {
				t.Fatalf("Load(%s) failed: %v", name, err)
			}
			if cfg.ListenAddr != "127.0.0.1:3457" {
				t.Errorf("ListenAddr = %q, want loopback default", cfg.ListenAddr)
			}
			if cfg.AdminToken != DefaultAdminToken {
				t.Errorf("AdminToken = %q, want the documented default", cfg.AdminToken)
			}
			if cfg.LogLevel != "info" {
				t.Errorf("LogLevel = %q, want info", cfg.LogLevel)
			}
		})
	}
}
