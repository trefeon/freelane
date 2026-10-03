package config

import (
	"os"
	"reflect"
	"testing"
)

func TestParsePinModel(t *testing.T) {
	got, err := parsePinModel("")
	if err != nil || got != nil {
		t.Fatalf("empty = %v, %v; want nil, nil", got, err)
	}
	// Legacy slot form still parses (migrated to stable keys downstream).
	got, err = parsePinModel("0:z-ai/glm-5.2;1:deepseek/deepseek-v4-flash")
	if err != nil {
		t.Fatalf("valid: %v", err)
	}
	want := map[string]string{
		"0": "z-ai/glm-5.2",
		"1": "deepseek/deepseek-v4-flash",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parse = %v, want %v", got, want)
	}
	// Stable account keys: account_id preferred, email fallback.
	got, err = parsePinModel("acct_01:z-ai/glm-5.2;hermes@example.com:deepseek/deepseek-v4-flash")
	if err != nil {
		t.Fatalf("stable: %v", err)
	}
	want = map[string]string{
		"acct_01":            "z-ai/glm-5.2",
		"hermes@example.com": "deepseek/deepseek-v4-flash",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stable parse = %v, want %v", got, want)
	}
	// Strict single-pin: an account takes exactly one model — comma lists,
	// extra colons and duplicate keys are rejected instead of silently
	// keeping the last write.
	for _, bad := range []string{
		"no-colon-here",
		"-1:model-a",
		"0:",
		"0:  ",
		"0:model-a,model-b",
		"0:model-a;0:model-b",
		"acct_01:model-a;acct_01:model-b",
		"1:model-a:extra",
		":model-a",
	} {
		if _, err := parsePinModel(bad); err == nil {
			t.Errorf("parse %q succeeded, want error", bad)
		}
	}
	// A non-numeric key is a stable account key, never a slot typo.
	if _, err := parsePinModel("x:model-a"); err != nil {
		t.Errorf("stable key parse = %v, want nil", err)
	}
}

func TestIsLegacyPinKey(t *testing.T) {
	for key, want := range map[string]bool{
		"":                   false,
		"0":                  true,
		"12":                 true,
		"00":                 true,
		"-1":                 false,
		"acct_01":            false,
		"hermes@example.com": false,
		"12345x":             false,
	} {
		if got := IsLegacyPinKey(key); got != want {
			t.Errorf("IsLegacyPinKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestFormatPinModelStable(t *testing.T) {
	if got := FormatPinModel(nil); got != "" {
		t.Errorf("empty = %q, want \"\"", got)
	}
	// Legacy slots ascend first, then stable keys in byte order.
	got := FormatPinModel(map[string]string{
		"hermes@example.com": "m-b",
		"1":                  "m-c",
		"acct_01":            "m-a",
		"0":                  "m-d",
	})
	want := "0:m-d;1:m-c;acct_01:m-a;hermes@example.com:m-b"
	if got != want {
		t.Errorf("format = %q, want %q", got, want)
	}
}

// TestPinModelDotenv verifies PIN_MODEL flows from .env through Load and
// that malformed values reject the config instead of silently misrouting
// quota.
func TestPinModelDotenv(t *testing.T) {
	clearEnv(t)

	content := "PIN_MODEL=0:z-ai/glm-5.2;1:deepseek/deepseek-v4-flash\n"
	if err := os.WriteFile(".env", []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := map[string]string{
		"0": "z-ai/glm-5.2",
		"1": "deepseek/deepseek-v4-flash",
	}
	if !reflect.DeepEqual(cfg.PinModel, want) {
		t.Errorf("PinModel = %v, want %v (from .env)", cfg.PinModel, want)
	}

	if err := os.WriteFile(".env", []byte("PIN_MODEL=banana\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(""); err == nil {
		t.Errorf("Load with malformed PIN_MODEL succeeded, want error")
	}
}
