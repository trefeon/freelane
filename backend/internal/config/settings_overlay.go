// DB settings overlay (ADR-0019): operator knobs persisted in SQLite that
// beat the .env file without rewriting it, so UI edits stick across
// restarts. Precedence, lowest to highest:
//
//	built-in defaults < JSON -config < .env file < DB overlay < process env
//
// Since the env-to-DB migration the overlay is the persisted home of the
// whole knob set, secrets included: the settings table lives in the dashboard
// DB file (0600, enforced at open), so ADMIN_TOKEN and API_KEYS rows are
// expected there. Explicit process env still wins
// at runtime — a migrated row never silently overrides the environment.
//
// The overlay lives in the generic settings table (store package) under
// OverlayRowKey namespacing; this package only defines the key contract and
// the load-time application, so the bottom-layer import rule holds (config
// imports nothing internal — the overlay arrives as a plain map via
// LoadOptions, read from the store by the caller).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// SettingsBlockedKeys names keys that may never live in the DB overlay
// (data-architecture decision, env-only): the readers consult the process
// environment (with a .env fallback where the loader wires one) and never
// the overlay, so a saved row would sit inert while looking live. POST
// rejects these with a 400 pointing at the environment/.env (see
// ValidateSettingValue and the settings handler's env-only gate, mirroring
// the ADMIN_FORCE_SECURE_COOKIES precedent); OverlayFromRows and
// applySettingsOverlay drop their rows so pre-existing rows go inert
// instead of shadowing, while DELETE :key still clears the raw row. Two
// notes:
//
//   - DB_PATH has no catalog entry, so OverlayFromRows still drops it as an
//     unknown key: the open path resolves the file from the process
//     environment before any overlay could load, and a row could never
//     repoint the live file.
//   - Process env still wins over the overlay at runtime for every key, so
//     a migrated row can never silently override an explicit environment.
var SettingsBlockedKeys = map[string]bool{
	"LOG_FILE":          true,
	"HTTP_READ_TIMEOUT": true,
}

// OverlayRowPrefix namespaces config overlays inside the generic settings
// table (store holds other control state under its own keys).
const OverlayRowPrefix = "config:"

// NormalizeSettingKey canonicalizes an operator-supplied key for lookup.
func NormalizeSettingKey(key string) string {
	return strings.ToUpper(strings.TrimSpace(key))
}

// IsSettingsBlocked reports whether key may never live in the DB overlay.
func IsSettingsBlocked(key string) bool {
	return SettingsBlockedKeys[NormalizeSettingKey(key)]
}

// LookupSetting returns the catalog entry for key (canonical form).
func LookupSetting(key string) (KeyDef, bool) {
	n := NormalizeSettingKey(key)
	for _, def := range keyCatalog {
		if def.Key == n {
			return def, true
		}
	}
	return KeyDef{}, false
}

// OverlayRowKey maps one canonical config key to its settings-table row.
func OverlayRowKey(key string) string {
	return OverlayRowPrefix + NormalizeSettingKey(key)
}

// OverlayFromRows extracts the DB overlay (canonical key -> raw value) from
// a full settings-table dump. Unknown, blocked, or malformed rows are
// skipped: the overlay only ever addresses writable catalog keys, and a
// non-empty value that fails ValidateSettingValue could never take effect
// (it would fail the POST gate), so a tampered or stale row must not poison
// the load. Empty values are kept as no-op pins: every override*From helper
// skips blanks, so they change nothing. The migration writes one row per
// catalog key (blanks included), so the overlay round-trips the full knob
// set; explicit process env still wins over every row at Load.
func OverlayFromRows(rows map[string]string) map[string]string {
	out := map[string]string{}
	for rowKey, value := range rows {
		rest, ok := strings.CutPrefix(rowKey, OverlayRowPrefix)
		if !ok {
			continue
		}
		n := NormalizeSettingKey(rest)
		if n == "" || IsSettingsBlocked(n) {
			continue
		}
		if _, known := LookupSetting(n); !known {
			continue
		}
		if strings.TrimSpace(value) != "" {
			if err := ValidateSettingValue(n, value); err != nil {
				continue
			}
		}
		out[n] = value
	}
	return out
}

// ValidateSettingValue checks one overlay write before it touches the DB:
// the key must be a known writable catalog key and the value must be one
// Load accepts. Secrets are storable: the settings table lives in the
// dashboard DB file (0600, enforced at open), which is the persisted home
// of the whole knob set since the env-to-DB migration. This gate rejects
// exactly what Load rejects — a value waved through here but refused by the
// POST handler's double-Load would cost the operator a 400 on something the
// gate just blessed, and a value rejected here that Load would take is a
// 400 on something that would have worked. Parse-only is not enough: an
// integer can parse yet fall outside its Load range (negatives), a duration
// can parse yet be one Validate refuses, a select can parse as text
// yet name no enumerant, and a float can parse yet be NaN/Inf/negative.
func ValidateSettingValue(key, value string) error {
	n := NormalizeSettingKey(key)
	if n == "" {
		return errors.New("setting key cannot be empty")
	}
	if IsSettingsBlocked(n) {
		return fmt.Errorf("%s cannot be stored as a DB overlay (env/.env only)", n)
	}
	def, ok := LookupSetting(n)
	if !ok {
		return fmt.Errorf("unknown setting %q", n)
	}
	v := strings.TrimSpace(value)
	if v == "" {
		return fmt.Errorf("%s value must not be empty (use DELETE to reset the key)", n)
	}
	switch def.Kind {
	case "bool":
		if _, ok := parseBool(v); !ok {
			return fmt.Errorf("%s must be a bool (true/false, 1/0, on/off, yes/no), got %q", n, value)
		}
	case "int":
		iv, ok := parseIntPtr(v)
		if !ok {
			return fmt.Errorf("%s must be an integer, got %q", n, value)
		}
		// Every surviving int knob rejects negatives at Load (Validate):
		// RATE_LIMIT_BURST cannot be negative, so the gate mirrors that
		// exactly.
		if *iv < 0 {
			return fmt.Errorf("%s cannot be negative (got %d)", n, *iv)
		}
	}
	// Select knobs are checked against their catalog enumerants with the
	// same case policy Load validates with: LOG_LEVEL rides the
	// case-insensitive slog mapping, while LOG_FORMAT compares exactly
	// (Load rejects "JSON").
	if def.Kind == "select" && len(def.Enum) > 0 {
		fold := n == "LOG_LEVEL"
		accepted := false
		for _, e := range def.Enum {
			if v == e || (fold && strings.EqualFold(v, e)) {
				accepted = true
				break
			}
		}
		if !accepted {
			return fmt.Errorf("%s must be one of: %s (got %q)", n, strings.Join(def.Enum, ", "), value)
		}
	}
	// RATE_LIMIT_PER_IP renders as a text knob but parses as a float, and
	// strconv.ParseFloat accepts NaN/Inf: Load (Validate) refuses
	// non-finite and negative values, so the gate matches it exactly.
	if n == "RATE_LIMIT_PER_IP" {
		fv, ok := parseFloatPtr(v)
		if !ok {
			return fmt.Errorf("%s must be a number (requests/second, 0 disables), got %q", n, value)
		}
		if math.IsNaN(*fv) || math.IsInf(*fv, 0) {
			return fmt.Errorf("%s must be a finite number (requests/second, 0 disables), got %q", n, value)
		}
		if *fv < 0 {
			return fmt.Errorf("%s cannot be negative (got %q)", n, value)
		}
	}
	// The remaining text knobs are free-form strings Load takes verbatim
	// (LISTEN_ADDR is validated by Load, but rejecting a bad address here
	// would only duplicate that check with a different message).
	return nil
}

// applySettingsOverlay layers the DB overlay onto raw between the .env file
// and the process environment (ADR-0019 precedence). It shares
// applyMappedValues with applyDotenv, so every key the loader parses is
// overlay-addressable by construction — no parallel key list to drift.
// Explicit process env still wins: Load applies the real-environment
// overrides after this overlay.
func applySettingsOverlay(raw *rawConfig, overlay map[string]string) {
	if len(overlay) == 0 {
		return
	}
	// Defense in depth: OverlayFromRows already drops these, but a caller
	// passing a hand-built map must not smuggle unknown rows into raw.
	filtered := make(map[string]string, len(overlay))
	for k, v := range overlay {
		n := NormalizeSettingKey(k)
		if n == "" || IsSettingsBlocked(n) {
			continue
		}
		if _, known := LookupSetting(n); !known {
			continue
		}
		filtered[n] = v
	}
	if len(filtered) == 0 {
		return
	}
	applyMappedValues(raw, func(name string) string { return filtered[name] })
}

// SettingSources reports, per catalog key, which precedence tier provides
// the effective value: "env" (explicit process environment), "db" (overlay),
// "file" (boot seed only: .env or JSON -config, consulted once at boot via
// the marker-gated migrateEnvToDB import, never written by dashboard
// mutations except the explicit break-glass POST /admin/config, and never
// re-read on the mutation path — direct file edits require a restart), or
// "default". It mirrors LoadOpts precedence without loading: env presence
// (non-blank value) > overlay membership > file membership.
func SettingSources(configPath string, overlay map[string]string) map[string]string {
	out := make(map[string]string, len(keyCatalog))
	dotenv := readDotenvFile()
	jsonKeys := readJSONKeys(configPath)
	for _, def := range keyCatalog {
		k := def.Key
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			out[k] = "env"
			continue
		}
		// Env-only keys never report db: OverlayFromRows already drops their
		// rows, but a hand-built overlay map must not resurrect a db tier the
		// loader would ignore (the reader never consults the overlay).
		if _, ok := overlay[k]; ok && !IsSettingsBlocked(k) {
			out[k] = "db"
			continue
		}
		if v, ok := dotenv[k]; ok && strings.TrimSpace(v) != "" {
			out[k] = "file"
			continue
		}
		if jsonKeys != nil {
			if raw, ok := jsonKeys[k]; ok && !jsonRawIsEmpty(raw) {
				out[k] = "file"
				continue
			}
		}
		out[k] = "default"
	}
	return out
}

// jsonRawIsEmpty reports whether a JSON -config value carries no effective
// setting: null, or a string that is empty or whitespace-only. Numbers,
// booleans, arrays, and objects always count as set (even 0/false/[] — the
// loader unmarshals those into explicit values, just as a "0" .env line
// counts as set on the dotenv tier).
func jsonRawIsEmpty(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return true
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return strings.TrimSpace(str) == ""
	}
	return false
}

// readDotenvFile returns the resolved .env pairs (nil when absent or
// unreadable — source resolution degrades to the remaining tiers, never an
// error on an admin read path).
func readDotenvFile() map[string]string {
	path := ResolveEnvFile()
	if path == "" {
		return nil
	}
	vals, err := readDotenv(path)
	if err != nil {
		return nil
	}
	return vals
}

// readJSONKeys returns the top-level key set of the JSON -config file (nil
// when none is configured or it cannot be read — same degrade rule as the
// .env tier above).
func readJSONKeys(configPath string) map[string]json.RawMessage {
	if strings.TrimSpace(configPath) == "" {
		return nil
	}
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil
	}
	return keys
}

// ApplyOverlay derives the post-mutation effective config from the live mem
// snapshot without touching disk (unified-store sync applier): the full
// effective knob set of base (via EffectiveOverlayMap, which captures
// file-seed values already in force) plus the incremental set/del delta,
// rebuilt through LoadOpts with SkipFiles (defaults + overlay + process
// env, full validation). No JSON -config read, no .env read. EnvFile is
// carried from base since no file was consulted. Blocked env-only keys
// stay inert via the OverlayFromRows/applySettingsOverlay gate, exactly
// like boot; the file-seed values they carry in base are preserved below
// (the skipped file tier cannot supply them, and the process env still
// wins whenever it pins the key).
func ApplyOverlay(base Config, set map[string]string, del []string) (Config, error) {
	full := EffectiveOverlayMap(base)
	// Knob deltas ride the full effective map (EffectiveOverlayMap
	// captures every in-force value), so sibling paths that share a
	// snapshot cannot lose each other's settings on an unrelated
	// mutation.
	merged := make(map[string]string, len(full))
	for k, v := range full {
		merged[k] = v
	}
	for k, v := range set {
		nk := NormalizeSettingKey(k)
		// Explicit deltas fail loud (400 upstream): a value no Load could
		// take must never silently no-op. Empty values are pins, not
		// values — the gate below keeps them unvalidated, like DB rows.
		if strings.TrimSpace(v) != "" {
			if err := ValidateSettingValue(nk, v); err != nil {
				return Config{}, err
			}
		}
		merged[nk] = v
	}
	for _, k := range del {
		delete(merged, NormalizeSettingKey(k))
	}
	// Gate the derived map exactly like DB rows (OverlayFromRows): a value
	// no Load could have produced (a hand-built snapshot carrying e.g. a
	// negative RATE_LIMIT_BURST, or a render/validate skew) falls back to
	// its default instead of poisoning the derivation — the same healing
	// the old loadConfig-per-mutation path got from the full Load. Empty
	// pins survive the gate, as do all
	// canonical renders of a validated base (no-op in production).
	rows := make(map[string]string, len(merged))
	for k, v := range merged {
		rows[OverlayRowKey(k)] = v
	}
	newCfg, err := LoadOpts("", LoadOptions{Overlay: OverlayFromRows(rows), SkipFiles: true})
	if err != nil {
		return Config{}, err
	}
	newCfg.EnvFile = base.EnvFile
	preserveBlockedFileSeed(&newCfg, base)
	return newCfg, nil
}

// preserveBlockedFileSeed carries the env-only (SettingsBlockedKeys) values
// the skipped file tier cannot supply: when the process environment does not
// pin the key, the effective value in force (base) survives the derivation
// instead of resetting to the built-in default.
func preserveBlockedFileSeed(newCfg *Config, base Config) {
	if !envPinsBlockedKey("LOG_FILE") {
		newCfg.LogFile = base.LogFile
	}
	if !envPinsBlockedKey("HTTP_READ_TIMEOUT") {
		newCfg.HTTPReadTimeout = base.HTTPReadTimeout
	}
}

// envPinsBlockedKey reports whether the process environment decides an
// env-only key's effective value: a non-blank value. Mirrors the loader's
// override*From skip-blank rule.
func envPinsBlockedKey(key string) bool {
	v, ok := os.LookupEnv(key)
	return ok && strings.TrimSpace(v) != ""
}
