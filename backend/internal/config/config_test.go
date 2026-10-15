package config

import (
	"os"
	"testing"
)

// envKeys lists every environment variable the package reads. Tests clear
// them all first so machine-level env can never leak into assertions.
// Sourced from ConfigEnvKeys() so it cannot drift from the loader.
var envKeys = ConfigEnvKeys()

// TestMain strips ambient freelane config env vars for the whole test
// binary (testutil.UnsetConfigEnvForTestMain). clearEnv in each test covers
// the per-test isolation, but a developer's exported LOG_LEVEL /
// MODELS_ALLOW / HTTP_READ_TIMEOUT would
// otherwise leak into package-level behavior before the first clearEnv runs.
func TestMain(m *testing.M) {
	unsetConfigEnvForTestMain()
	os.Exit(m.Run())
}

func clearEnv(t *testing.T) {
	t.Helper()
	// Isolate from any real ./.env in the working directory (the repo ships
	// a gitignored .env) — Load() reads it by default.
	t.Chdir(t.TempDir())
	for _, k := range envKeys {
		t.Setenv(k, "")
	}
}

func TestSplitList(t *testing.T) {
	got := splitList(" a, b ,,c , d\n e\r f ")
	want := []string{"a", "b", "c", "d", "e", "f"}
	if !equalStrings(got, want) {
		t.Errorf("splitList = %v, want %v", got, want)
	}
}

func TestDedupeStrings(t *testing.T) {
	got := dedupeStrings([]string{"a", " a ", "b", "", "b"})
	want := []string{"a", "b"}
	if !equalStrings(got, want) {
		t.Errorf("dedupeStrings = %v, want %v", got, want)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestDedupeAPIKeys asserts the dedupeStrings pass for API_KEYS when the
// same value appears multiple times in one env value.
func TestDedupeAPIKeys(t *testing.T) {
	clearEnv(t)
	t.Setenv("API_KEYS", "k1,k2,k1, k1")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := []string{"k1", "k2"}; !equalStrings(cfg.APIKeys, want) {
		t.Errorf("APIKeys = %v, want %v (deduped)", cfg.APIKeys, want)
	}
}
