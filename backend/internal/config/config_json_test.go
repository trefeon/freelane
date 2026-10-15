package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadFromFile(t *testing.T) {
	clearEnv(t)

	json := `{
		"LISTEN_ADDR": ":9999",
		"API_KEYS": ["k1"],
		"LOG_FILE": "proxy.log",
		"LOG_LEVEL": "warn",
		"RATE_LIMIT_PER_IP": 2.5,
		"RATE_LIMIT_BURST": 5,
		"MODELS_ALLOW": ["deepseek/deepseek-v4-flash"],
		"COMPRESS_PROMPT": "true",
		"HTTP_READ_TIMEOUT": "90s"
	}`
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.ListenAddr != ":9999" {
		t.Errorf("ListenAddr = %q, want :9999", cfg.ListenAddr)
	}
	if want := []string{"k1"}; !equalStrings(cfg.APIKeys, want) {
		t.Errorf("APIKeys = %v, want %v", cfg.APIKeys, want)
	}
	if cfg.LogFile != "proxy.log" {
		t.Errorf("LogFile = %q, want proxy.log", cfg.LogFile)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn", cfg.LogLevel)
	}
	if cfg.RateLimitPerIP != 2.5 || cfg.RateLimitBurst != 5 {
		t.Errorf("RateLimit = (%v, %v), want (2.5, 5)", cfg.RateLimitPerIP, cfg.RateLimitBurst)
	}
	if want := []string{"deepseek/deepseek-v4-flash"}; !equalStrings(cfg.ModelsAllow, want) {
		t.Errorf("ModelsAllow = %v, want %v", cfg.ModelsAllow, want)
	}
	if !cfg.CompressPrompt {
		t.Error("CompressPrompt = false, want true")
	}
	if cfg.HTTPReadTimeout != 90*time.Second {
		t.Errorf("HTTPReadTimeout = %v, want 90s", cfg.HTTPReadTimeout)
	}
}

func TestEnvOverridesFile(t *testing.T) {
	clearEnv(t)

	path := filepath.Join(t.TempDir(), "config.json")
	json := `{
		"LISTEN_ADDR": ":9999",
		"API_KEYS": ["file-key"],
		"LOG_LEVEL": "info",
		"RATE_LIMIT_BURST": 4
	}`
	if err := os.WriteFile(path, []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LISTEN_ADDR", ":7777")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("API_KEYS", "env-k1, env-k2 ,env-k1")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.ListenAddr != ":7777" {
		t.Errorf("ListenAddr = %q, want :7777 (env wins)", cfg.ListenAddr)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug (env wins)", cfg.LogLevel)
	}
	if want := []string{"env-k1", "env-k2"}; !equalStrings(cfg.APIKeys, want) {
		t.Errorf("APIKeys = %v, want %v (env wins, trimmed, deduped)", cfg.APIKeys, want)
	}
	if cfg.RateLimitBurst != 4 {
		t.Errorf("RateLimitBurst = %d, want 4 (file value kept)", cfg.RateLimitBurst)
	}
}

func TestBadFile(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load of malformed JSON succeeded, want error")
		return
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("Load of missing file succeeded, want error")
		return
	}
}

// TestConfigJSONStripsBOM is the B3 regression: a UTF-8 BOM at the start of
// a -config JSON file (Windows editors/PowerShell writers) must not break
// json.Unmarshal — every other file reader in the package strips it.
func TestConfigJSONStripsBOM(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.json")
	data := "\xef\xbb\xbf" + `{"LISTEN_ADDR":":9999","API_KEYS":["from-json"]}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load of BOM'd config.json: %v", err)
	}
	if cfg.ListenAddr != ":9999" {
		t.Errorf("ListenAddr = %q, want :9999 (BOM must not corrupt the first key)", cfg.ListenAddr)
	}
	if got := cfg.APIKeys; len(got) != 1 || got[0] != "from-json" {
		t.Errorf("APIKeys = %v, want [from-json]", got)
	}
}

// TestModelsAllowParsing verifies MODELS_ALLOW loads from env (single, multi,
// whitespace, empty), JSON (array and comma-separated string), and .env,
// landing in Config.ModelsAllow as an exact-id []string (drops empties).
func TestModelsAllowParsing(t *testing.T) {
	t.Run("env single", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("MODELS_ALLOW", "deepseek/deepseek-v4-flash")
		cfg, err := Load("")
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"deepseek/deepseek-v4-flash"}; !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v", cfg.ModelsAllow, want)
		}
	})
	t.Run("env multi whitespace", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("MODELS_ALLOW", " deepseek/deepseek-v4-flash , z-ai/glm-5.2 , ,mimo/mimo-v2.5 ")
		cfg, err := Load("")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"deepseek/deepseek-v4-flash", "z-ai/glm-5.2", "mimo/mimo-v2.5"}
		if !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v", cfg.ModelsAllow, want)
		}
	})
	t.Run("empty is no restriction", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("MODELS_ALLOW", "  , ")
		cfg, err := Load("")
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.ModelsAllow) != 0 {
			t.Errorf("ModelsAllow = %v, want empty (no restriction)", cfg.ModelsAllow)
		}
	})
	t.Run("JSON array", func(t *testing.T) {
		clearEnv(t)
		path := filepath.Join(t.TempDir(), "config.json")
		json := `{
			"MODELS_ALLOW": ["deepseek/deepseek-v4-flash", "z-ai/glm-5.2"]
		}`
		if err := os.WriteFile(path, []byte(json), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load (JSON array): %v", err)
		}
		want := []string{"deepseek/deepseek-v4-flash", "z-ai/glm-5.2"}
		if !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v", cfg.ModelsAllow, want)
		}
	})
	t.Run("JSON string", func(t *testing.T) {
		clearEnv(t)
		path := filepath.Join(t.TempDir(), "config.json")
		json := `{
			"MODELS_ALLOW": "deepseek/deepseek-v4-flash, z-ai/glm-5.2"
		}`
		if err := os.WriteFile(path, []byte(json), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load (JSON string): %v", err)
		}
		want := []string{"deepseek/deepseek-v4-flash", "z-ai/glm-5.2"}
		if !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v", cfg.ModelsAllow, want)
		}
	})
	t.Run("env overrides JSON", func(t *testing.T) {
		clearEnv(t)
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"MODELS_ALLOW":["from-json"]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("MODELS_ALLOW", "from-env")
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if want := []string{"from-env"}; !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v (env beats JSON)", cfg.ModelsAllow, want)
		}
	})
	t.Run("dotenv", func(t *testing.T) {
		clearEnv(t)
		if err := os.WriteFile(".env", []byte("MODELS_ALLOW=deepseek/deepseek-v4-flash, mimo/mimo-v2.5\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load (.env): %v", err)
		}
		want := []string{"deepseek/deepseek-v4-flash", "mimo/mimo-v2.5"}
		if !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v (from .env)", cfg.ModelsAllow, want)
		}
	})
	t.Run("dotenv env wins", func(t *testing.T) {
		clearEnv(t)
		if err := os.WriteFile(".env", []byte("MODELS_ALLOW=from-dotenv\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("MODELS_ALLOW", "from-env")
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if want := []string{"from-env"}; !equalStrings(cfg.ModelsAllow, want) {
			t.Errorf("ModelsAllow = %v, want %v (env beats .env)", cfg.ModelsAllow, want)
		}
	})
}

// TestPrecedenceChainSingleLoad exercises the full defaults < JSON < .env <
// env chain in ONE Load: a key provided at every level resolves to the env
// value, a JSON-only key survives, a .env-only key applies, and an env-only
// key applies.
func TestPrecedenceChainSingleLoad(t *testing.T) {
	clearEnv(t)

	path := filepath.Join(t.TempDir(), "config.json")
	json := `{
		"LISTEN_ADDR": ":9999",
		"LOG_FILE": "from-json.log",
		"MODELS_ALLOW": ["json-model"]
	}`
	if err := os.WriteFile(path, []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(".env", []byte("LISTEN_ADDR=:1111\nLOG_LEVEL=info\nDEVTOOLS_ENABLED=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LISTEN_ADDR", ":7777")
	t.Setenv("LOG_LEVEL", "warn")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != ":7777" {
		t.Errorf("ListenAddr = %q, want :7777 (env > .env > JSON)", cfg.ListenAddr)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn (env beats .env)", cfg.LogLevel)
	}
	if cfg.LogFile != "from-json.log" {
		t.Errorf("LogFile = %q, want from-json.log (JSON-only key survives)", cfg.LogFile)
	}
	if want := []string{"json-model"}; !equalStrings(cfg.ModelsAllow, want) {
		t.Errorf("ModelsAllow = %v, want %v (JSON-only key survives)", cfg.ModelsAllow, want)
	}
	if !cfg.DevToolsEnabled {
		t.Error("DevToolsEnabled = false, want true (.env-only key applies)")
	}
}

// TestAdminToken verifies ADMIN_TOKEN loads from env, JSON config, and .env
// with the standard precedence (env > .env > JSON).
func TestAdminToken(t *testing.T) {
	clearEnv(t)
	t.Setenv("ADMIN_TOKEN", "from-env")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load (env): %v", err)
	}
	if cfg.AdminToken != "from-env" {
		t.Errorf("AdminToken = %q, want from-env (env)", cfg.AdminToken)
	}

	// JSON file value loses to the environment.
	if err := os.WriteFile("cfg.json", []byte(`{"ADMIN_TOKEN":"from-json"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load("cfg.json")
	if err != nil {
		t.Fatalf("Load (json): %v", err)
	}
	if cfg.AdminToken != "from-env" {
		t.Errorf("AdminToken = %q, want from-env (env beats JSON)", cfg.AdminToken)
	}

	// dotenv value applies when the environment is empty, and wins over JSON.
	clearEnv(t)
	if err := os.WriteFile(".env", []byte("ADMIN_TOKEN=from-dotenv\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// clearEnv chdirs to a fresh temp dir, so the cfg.json written above is
	// no longer in the working directory; re-write it next to .env.
	if err := os.WriteFile("cfg.json", []byte(`{"ADMIN_TOKEN":"from-json"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load("cfg.json")
	if err != nil {
		t.Fatalf("Load (dotenv): %v", err)
	}
	if cfg.AdminToken != "from-dotenv" {
		t.Errorf("AdminToken = %q, want from-dotenv (.env beats JSON)", cfg.AdminToken)
	}
}

func TestAdminTokenDefault(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AdminToken != DefaultAdminToken {
		t.Errorf("AdminToken = %q, want default %q", cfg.AdminToken, DefaultAdminToken)
	}
	if !cfg.IsDefaultAdminToken() {
		t.Errorf("IsDefaultAdminToken() = false, want true")
	}

	t.Setenv("ADMIN_TOKEN", "custom-token")
	cfg2, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg2.AdminToken != "custom-token" {
		t.Errorf("AdminToken = %q, want custom-token", cfg2.AdminToken)
	}
	if cfg2.IsDefaultAdminToken() {
		t.Errorf("IsDefaultAdminToken() = true, want false")
	}
}
