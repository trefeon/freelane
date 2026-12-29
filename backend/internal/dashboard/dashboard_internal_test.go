package dashboard

// Internal (package dashboard) unit tests for the pure rendering helpers the
// surviving view models use.

import (
	"freelane/backend/internal/config"
	"freelane/backend/internal/testutil"
	"strings"
	"testing"
)

// TestConfigDataEffectiveRows pins the Effective table contract: every
// catalog key appears exactly once, unset LOG_LEVEL renders the effective
// default (debug), and secret list-valued keys render counts — never raw
// joins (DASH-EXPOSURE-005).
func TestConfigDataEffectiveRows(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	cfg := &config.Config{
		APIKeys: []string{"sk-client-1", "sk-client-2"},
	}
	d := New(func() *config.Config { return cfg }, nil, nil)
	cd := d.configData()

	seen := map[string]int{}
	for _, kv := range cd.Effective {
		seen[kv.Key]++
		if kv.Key == "API_KEYS" && (strings.Contains(kv.Value, "sk-client") || strings.Contains(kv.Value, ",")) {
			t.Errorf("API_KEYS row leaks raw values: %q", kv.Value)
		}
	}
	for _, k := range []string{"LOG_LEVEL", "API_KEYS", "ADMIN_TOKEN", "RATE_LIMIT_PER_IP", "MODELS_ALLOW"} {
		if seen[k] != 1 {
			t.Errorf("Effective rows for %s = %d, want exactly 1", k, seen[k])
		}
	}
	if len(cd.Effective) != len(config.Catalog()) {
		t.Errorf("Effective rows = %d, want one per catalog key (%d)", len(cd.Effective), len(config.Catalog()))
	}
	for _, kv := range cd.Effective {
		if kv.Key == "LOG_LEVEL" && kv.Value != "debug" {
			t.Errorf("LOG_LEVEL effective row = %q, want the debug default", kv.Value)
		}
	}
}
