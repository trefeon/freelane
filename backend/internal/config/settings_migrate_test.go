package config

import (
	"reflect"
	"testing"
)

// TestEffectiveOverlayCoversCatalog pins the migration contract: every
// catalog key exports a row, so a fresh env-only boot lands all knobs as
// config: rows plus the marker.
func TestEffectiveOverlayCoversCatalog(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	cfg, err := LoadOpts("", LoadOptions{})
	if err != nil {
		t.Fatalf("LoadOpts: %v", err)
	}
	exported := EffectiveOverlayMap(cfg)
	for _, def := range Catalog() {
		if _, ok := exported[def.Key]; !ok {
			t.Errorf("EffectiveOverlayMap lacks catalog key %s", def.Key)
		}
	}
	if len(exported) != len(Catalog()) {
		t.Errorf("EffectiveOverlayMap has %d keys for %d catalog keys", len(exported), len(Catalog()))
	}
}

// TestEffectiveOverlayRoundTrip pins the DB-alone boot: env-set values
// (fake only) export to overlay rows that reproduce the identical effective
// config once the environment is cleared — the migrated user runs from the
// DB alone. The marker and foreign-namespace rows must not leak into the
// overlay.
func TestEffectiveOverlayRoundTrip(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	envSet := map[string]string{
		"ADMIN_TOKEN":          "fb-test-fake-admin-1",
		"API_KEYS":             "fb-test-fake-client-1",
		"LOG_LEVEL":            "debug",
		"RATE_LIMIT_BURST":     "7",
		"MODELS_ALLOW":         "deepseek/deepseek-v4-flash",
		"REASONING_IN_CONTENT": "thinking",
		"RATE_LIMIT_PER_IP":    "2.5",
	}
	for k, v := range envSet {
		t.Setenv(k, v)
	}
	cfgEnv, err := LoadOpts("", LoadOptions{})
	if err != nil {
		t.Fatalf("LoadOpts from env: %v", err)
	}
	exported := EffectiveOverlayMap(cfgEnv)

	// Simulate the settings-table dump: namespaced rows plus the marker and
	// foreign rows the overlay must ignore.
	rows := make(map[string]string, len(exported)+3)
	for k, v := range exported {
		rows[OverlayRowKey(k)] = v
	}
	rows[MigrationMarkerRow] = MigrationMarkerValue
	rows["theme"] = "dark"
	rows["config:NOPE_NOT_A_KEY"] = "x"
	ov := OverlayFromRows(rows)
	if _, ok := ov["MIGRATED_ENV_V1"]; ok {
		t.Errorf("OverlayFromRows leaked the marker row into the overlay: %v", ov)
	}
	// Env-only rows are inert by design: the export still snapshots every
	// catalog key (docs/introspection), but OverlayFromRows drops the
	// blocked ones before they could shadow.
	wantKept := 0
	for k := range exported {
		if !IsSettingsBlocked(k) {
			wantKept++
		}
	}
	if len(ov) != wantKept {
		t.Errorf("OverlayFromRows kept %d of %d overlay-addressable rows (exported %d incl. inert env-only)", len(ov), wantKept, len(exported))
	}

	// DB-alone boot: the environment no longer pins anything.
	for k := range envSet {
		t.Setenv(k, "")
	}
	cfgDB, err := LoadOpts("", LoadOptions{Overlay: ov})
	if err != nil {
		t.Fatalf("LoadOpts from overlay: %v", err)
	}
	if !reflect.DeepEqual(cfgDB, cfgEnv) {
		t.Errorf("DB-alone config differs from env config:\nDB:  %+v\nENV: %+v", cfgDB, cfgEnv)
	}
}

// TestMigratedKeysReportDB pins the dashboard tier tags: every migrated
// overlay-addressable key reports source=db once its row exists (env still
// wins when set). The env-only LOG_FILE row is inert and never reports db.
func TestMigratedKeysReportDB(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	overlay := map[string]string{
		"ADMIN_TOKEN": "fb-test-fake-admin-1",
		"API_KEYS":    "fb-test-fake-client-1",
		"LOG_LEVEL":   "debug",
		"LOG_FILE":    "proxy.log",
	}
	sources := SettingSources("", overlay)
	for _, k := range []string{"ADMIN_TOKEN", "API_KEYS", "LOG_LEVEL"} {
		if sources[k] != "db" {
			t.Errorf("%s source = %q, want db", k, sources[k])
		}
	}
	if sources["LOG_FILE"] == "db" {
		t.Errorf("LOG_FILE source = db for an inert env-only row, want env/file/default")
	}
	t.Setenv("ADMIN_TOKEN", "fb-test-fake-env-admin-1")
	if sources := SettingSources("", overlay); sources["ADMIN_TOKEN"] != "env" {
		t.Errorf("ADMIN_TOKEN source = %q with env set, want env", sources["ADMIN_TOKEN"])
	}
}
