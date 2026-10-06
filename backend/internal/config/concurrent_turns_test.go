package config

import (
	"testing"
)

// TestConcurrentTurnsLoadChain pins the full knob chain for CONCURRENT_TURNS:
// catalog entry (bool, default false), loader default, env override, DB
// overlay override, the POST gate, and the dashboard renderer. The overlay
// validator needs no per-key branch: Kind bool rides the generic gate.
func TestConcurrentTurnsLoadChain(t *testing.T) {
	def, ok := LookupSetting("CONCURRENT_TURNS")
	if !ok {
		t.Fatal("CONCURRENT_TURNS missing from the catalog (dashboard form has no row)")
	}
	if def.Kind != "bool" {
		t.Errorf("CONCURRENT_TURNS kind = %q, want bool (switch control)", def.Kind)
	}
	if def.Default != "false" {
		t.Errorf("CONCURRENT_TURNS default = %q, want false (FIFO gate stays)", def.Default)
	}
	if def.Group != GroupPool {
		t.Errorf("CONCURRENT_TURNS group = %q, want %q", def.Group, GroupPool)
	}
	if def.Hidden {
		t.Error("CONCURRENT_TURNS hidden = true, want false (Advanced section renders it)")
	}

	unsetConfigEnv(t)
	t.Setenv("AUTH_TOKENS", "tok-1")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ConcurrentTurns {
		t.Error("ConcurrentTurns = true, want false (loader default keeps the FIFO gate)")
	}

	t.Setenv("CONCURRENT_TURNS", "true")
	cfg, err = Load("")
	if err != nil {
		t.Fatalf("Load with CONCURRENT_TURNS=true: %v", err)
	}
	if !cfg.ConcurrentTurns {
		t.Error("ConcurrentTurns = false with CONCURRENT_TURNS=true, want true (env tier)")
	}

	// The DB overlay tier shares applyMappedValues with .env, so one overlay
	// read proves both.
	t.Setenv("CONCURRENT_TURNS", "")
	overlaid, err := LoadOpts("", LoadOptions{Overlay: map[string]string{"CONCURRENT_TURNS": "true"}})
	if err != nil {
		t.Fatalf("LoadOpts overlay: %v", err)
	}
	if !overlaid.ConcurrentTurns {
		t.Error("ConcurrentTurns = false with overlay true, want true (DB tier)")
	}

	for _, value := range []string{"true", "false", "1", "0", "on", "off", "yes", "no"} {
		if err := ValidateSettingValue("CONCURRENT_TURNS", value); err != nil {
			t.Errorf("ValidateSettingValue(CONCURRENT_TURNS, %q) = %v, want nil", value, err)
		}
	}
	if err := ValidateSettingValue("CONCURRENT_TURNS", "sometimes"); err == nil {
		t.Error("ValidateSettingValue(CONCURRENT_TURNS, sometimes) accepted, want a bool rejection")
	}

	rendered := ""
	for _, entry := range cfg.Data() {
		if entry.Key == "CONCURRENT_TURNS" {
			rendered = entry.Value
		}
	}
	if rendered != "true" {
		t.Errorf("Data()[CONCURRENT_TURNS] = %q, want true (dashboard shows the env value)", rendered)
	}
}
