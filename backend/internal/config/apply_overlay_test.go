package config

// Unified-store derivation tests: ApplyOverlay rebuilds the effective config
// from the live mem snapshot without touching disk (SkipFiles), so
// dashboard mutations never re-read the boot seed.

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// applyBase loads a config from a temp seed (.env + JSON) with ambient env
// stripped, mirroring boot precedence.
func applyBase(t *testing.T, envContent string, jsonContent string) Config {
	t.Helper()
	unsetConfigEnv(t)
	t.Chdir(t.TempDir())
	if envContent != "" {
		if err := os.WriteFile(".env", []byte(envContent), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	configPath := ""
	if jsonContent != "" {
		configPath = filepath.Join(t.TempDir(), "cfg.json")
		if err := os.WriteFile(configPath, []byte(jsonContent), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load seed: %v", err)
	}
	return cfg
}

// TestApplyOverlayIdentity pins the sync-applier fidelity contract: with an
// empty delta the derivation reproduces the boot snapshot exactly (same
// effective knobs, same EnvFile), except the display-default LOG_LEVEL,
// which canonicalizes unset to "debug" — behaviorally identical (every
// resolveLogLevel path lands on debug).
func TestApplyOverlayIdentity(t *testing.T) {
	base := applyBase(t,
		"LOG_LEVEL=info\nLOG_FILE=/tmp/fb.log\nRATE_LIMIT_PER_IP=1.5\nDASHBOARD_REQUIRE_LOGIN=false\n",
		`{"MODELS_ALLOW":["deepseek/deepseek-v4-flash"]}`)
	derived, err := ApplyOverlay(base, nil, nil)
	if err != nil {
		t.Fatalf("ApplyOverlay identity: %v", err)
	}
	if derived.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want seeded info", derived.LogLevel)
	}
	// The one sanctioned canonicalization is the display-default LOG_LEVEL
	// (unset renders "debug"); normalize it, then demand exactness.
	want := base
	want.LogLevel = derived.LogLevel
	if base.LogLevel == "" && derived.LogLevel != "debug" {
		t.Errorf("unset LOG_LEVEL derived = %q, want debug canonicalization", derived.LogLevel)
	}
	if !reflect.DeepEqual(derived, want) {
		t.Errorf("ApplyOverlay identity diverged:\nbase    %+v\nderived %+v", base, derived)
	}
}

// TestApplyOverlaySetDel pins delta semantics: set overrides one knob while
// every other effective knob (including file-seed values) survives, and del
// drops an overlay key back to its seed/default.
func TestApplyOverlaySetDel(t *testing.T) {
	base := applyBase(t, "LOG_LEVEL=info\nRATE_LIMIT_PER_IP=1.5\nDASHBOARD_REQUIRE_LOGIN=false\n", "")
	set, err := ApplyOverlay(base, map[string]string{"DASHBOARD_REQUIRE_LOGIN": "true", "LOG_LEVEL": "warn"}, nil)
	if err != nil {
		t.Fatalf("ApplyOverlay set: %v", err)
	}
	if !set.DashboardRequireLogin {
		t.Error("DASHBOARD_REQUIRE_LOGIN not applied")
	}
	if set.LogLevel != "warn" {
		t.Errorf("LOG_LEVEL = %q, want warn", set.LogLevel)
	}
	if set.RateLimitPerIP != 1.5 {
		t.Errorf("RATE_LIMIT_PER_IP = %v, want file-seed 1.5 preserved", set.RateLimitPerIP)
	}

	// Del: overlay-provided knob falls back to the built-in default the
	// derivation carries through the full effective map.
	withOverlay, err := ApplyOverlay(base, map[string]string{"LOG_LEVEL": "trace"}, nil)
	if err != nil {
		t.Fatalf("ApplyOverlay set LOG_LEVEL: %v", err)
	}
	if withOverlay.LogLevel != "trace" {
		t.Fatalf("LOG_LEVEL = %q, want trace", withOverlay.LogLevel)
	}
	back, err := ApplyOverlay(withOverlay, nil, []string{"LOG_LEVEL"})
	if err != nil {
		t.Fatalf("ApplyOverlay del: %v", err)
	}
	// The full effective map (which the del derives from) carries trace, so
	// del of a key absent from every lower tier falls to the loader's raw
	// default — "" (use the process default), which display renders as
	// "debug" — exactly like deleting an overlay row for a defaulted knob.
	if back.LogLevel != "" {
		t.Errorf("LOG_LEVEL after del = %q, want the raw default \"\"", back.LogLevel)
	}
}

// TestApplyOverlayPreservesBlockedFileSeed pins the file-seed carry for
// env-only keys: the skipped file tier cannot supply them, so an
// unrelated mutation must not reset LOG_FILE/HTTP_READ_TIMEOUT to
// defaults. Process env still wins when pinned.
func TestApplyOverlayPreservesBlockedFileSeed(t *testing.T) {
	base := applyBase(t,
		"LOG_FILE=/tmp/seed.log\nHTTP_READ_TIMEOUT=90s\n",
		"")
	if base.LogFile != "/tmp/seed.log" || base.HTTPReadTimeout.Seconds() != 90 {
		t.Fatalf("seed did not land: %+v", base)
	}
	derived, err := ApplyOverlay(base, map[string]string{"RATE_LIMIT_PER_IP": "2"}, nil)
	if err != nil {
		t.Fatalf("ApplyOverlay: %v", err)
	}
	if derived.LogFile != "/tmp/seed.log" {
		t.Errorf("LOG_FILE = %q, want file-seed preserved", derived.LogFile)
	}
	if derived.HTTPReadTimeout.Seconds() != 90 {
		t.Errorf("HTTPReadTimeout = %v, want file-seed 90s preserved", derived.HTTPReadTimeout)
	}
	if derived.RateLimitPerIP != 2 {
		t.Errorf("RATE_LIMIT_PER_IP = %v, want the derivation-set 2", derived.RateLimitPerIP)
	}

	t.Run("env-pin-wins", func(t *testing.T) {
		unsetConfigEnv(t)
		t.Setenv("LOG_FILE", "/tmp/env.log")
		derived, err := ApplyOverlay(base, map[string]string{"RATE_LIMIT_PER_IP": "2"}, nil)
		if err != nil {
			t.Fatalf("ApplyOverlay: %v", err)
		}
		if derived.LogFile != "/tmp/env.log" {
			t.Errorf("LOG_FILE = %q, want env pin", derived.LogFile)
		}
	})
}

// TestApplyOverlayNeverReadsFiles pins SkipFiles: a .env created AFTER the
// mem snapshot (post-boot edit without restart) is invisible to the
// derivation — the file tier is boot seed only.
func TestApplyOverlayNeverReadsFiles(t *testing.T) {
	unsetConfigEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	base, err := Load("")
	if err != nil {
		t.Fatalf("Load without seed: %v", err)
	}
	// Post-snapshot .env: every value here contradicts the mem snapshot
	// (defaults subbed for seed). The derivation must see none of it.
	if err := os.WriteFile(".env", []byte("DASHBOARD_REQUIRE_LOGIN=false\nRATE_LIMIT_PER_IP=25\nLOG_LEVEL=trace\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	derived, err := ApplyOverlay(base, map[string]string{"RATE_LIMIT_BURST": "3"}, nil)
	if err != nil {
		t.Fatalf("ApplyOverlay: %v", err)
	}
	if !derived.DashboardRequireLogin {
		t.Error("derivation re-read a post-snapshot .env (DASHBOARD_REQUIRE_LOGIN leaked in)")
	}
	if derived.RateLimitPerIP != 0 {
		t.Errorf("RATE_LIMIT_PER_IP = %v, want default 0 (post-snapshot .env leaked in)", derived.RateLimitPerIP)
	}
	if derived.RateLimitBurst != 3 {
		t.Errorf("RateLimitBurst = %d, want 3", derived.RateLimitBurst)
	}
	if derived.EnvFile != base.EnvFile {
		t.Errorf("EnvFile = %q, want carried %q", derived.EnvFile, base.EnvFile)
	}
}

// TestApplyOverlayRejectsBadValues pins validation on the derivation path:
// a bad duration/number/enum fails here (400 upstream) instead of
// persisting a row that can never apply.
func TestApplyOverlayRejectsBadValues(t *testing.T) {
	base := applyBase(t, "LOG_LEVEL=info\n", "")
	for key, val := range map[string]string{
		"HTTP_READ_TIMEOUT": "forever",
		"LOG_LEVEL":         "bogus",
		"RATE_LIMIT_PER_IP": "-1",
	} {
		if _, err := ApplyOverlay(base, map[string]string{key: val}, nil); err == nil {
			t.Errorf("ApplyOverlay(%s=%q) = nil error, want rejection", key, val)
		}
	}
}
