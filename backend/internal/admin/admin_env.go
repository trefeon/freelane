package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"freelane/backend/internal/config"
	"freelane/backend/internal/dashboard"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
)

const maxEnvSize = 64 << 10

// updateEnvKeys, updateAuthTokensEnv, and restoreEnvFile (the dual-write
// .env leg) are removed (unified-store): files are boot seed only. Overlay
// mutations persist rows behind through the WAL spill (see overlayWrite);
// the explicit break-glass POST /admin/config below is the one remaining
// file writer, invoked deliberately.

func (a *adminHandlers) handleConfigSave(w http.ResponseWriter, r *http.Request) {
	// Resolve ONCE at write time: the dashboard must write the same file the
	// loader would read (cwd wins, else the platform config dir) — a stray
	// ./.env with the defaults template silently becomes authoritative
	// otherwise (issue #234).
	envPath := config.EnvFileForWrite()
	r.Body = http.MaxBytesReader(w, r.Body, maxEnvSize)

	// The dashboard posts application/x-www-form-urlencoded
	// (name="content", the Client API Keys editor's add/remove);
	// a raw urlencoded body written verbatim as .env would
	// become "content=KEY=VALUE..." and destroy the file. Programmatic
	// clients (text/plain) post the raw .env text and keep the raw path.
	var content []byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			a.dash.RenderConfigResult(w, r, false, "Failed to read request form.")
			return
		}
		content = []byte(r.FormValue("content"))
	} else {
		var err error
		content, err = io.ReadAll(r.Body)
		if err != nil {
			a.dash.RenderConfigResult(w, r, false, "Failed to read request body.")
			return
		}
	}

	// Guard: an empty payload (urlencoded POST without content=, or an empty
	// text/plain body) must never write an empty .env. config.Load succeeds
	// on an empty file with built-in defaults, so the write would silently
	// wipe the operator's ADMIN_TOKEN/API_KEYS/LOG_* settings while
	// reporting a green "Saved and reloaded". Reject it and leave the file
	// untouched.
	if len(bytes.TrimSpace(content)) == 0 {
		a.dash.RenderConfigResult(w, r, false, "Configuration rejected: empty .env content — nothing to save.")
		return
	}

	a.adminSaveMu.Lock()
	defer a.adminSaveMu.Unlock()

	old, oldErr := os.ReadFile(envPath)
	if err := config.WriteFileAtomic(envPath, content); err != nil {
		a.dash.RenderConfigResult(w, r, false, "Failed to write .env: "+err.Error())
		return
	}
	newCfg, err := a.LoadConfig()
	if err != nil {
		switch {
		case oldErr == nil:
			_ = config.WriteFileAtomic(envPath, old)
		case errors.Is(oldErr, os.ErrNotExist):
			// The .env did not exist before the save: remove the rejected
			// write so the state matches.
			_ = os.Remove(envPath)
		default:
			// The previous .env existed but was unreadable (permissions, ACL):
			// deleting it would destroy the operator's file. Leave the newly
			// written content and warn — a restore is impossible without the
			// old bytes.
			a.logfunc().Warn("dashboard config save rejected; previous .env unreadable, not restored", "readErr", oldErr, "err", err)
		}
		a.logfunc().Warn("dashboard config save rejected", "err", err)
		a.dash.RenderConfigResult(w, r, false, "Configuration rejected: "+err.Error())
		return
	}
	oldCfg := a.cfgLoad()
	a.ApplyReloadedConfig(&newCfg)
	a.logfunc().Info("dashboard config saved and reloaded",
		"remote", remoteHost(r), "changed_keys", changedConfigKeys(oldCfg, &newCfg))
	if keys := envOverrideKeys(content); len(keys) > 0 {
		// The file was written and the config reloaded, but a real process
		// environment variable outranks the .env file (precedence
		// env > .env > JSON), so those values are in force from the
		// environment, NOT from the saved file. Report fail-loud but keep
		// the 200 status: the write itself succeeded and rolling back could
		// not beat the environment (matching the token-path semantics).
		message := fmt.Sprintf("saved, but these keys are overridden by the process environment and will only apply after restart: %s",
			strings.Join(keys, ", "))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(dashboard.ConfigSaveResponse{Message: message})
		return
	}
	// Restart-only knobs: the save succeeded and the reload re-applied
	// everything the live objects can move, but the listed keys need a
	// restart to take effect on the live clients (they are snapshotted at
	// boot). Report them explicitly so the save response
	// cannot read as a full live update.
	if restartOnly := changedRestartOnlyKeys(oldCfg, &newCfg); len(restartOnly) > 0 {
		message := fmt.Sprintf("Saved and reloaded. These keys apply after restart only: %s."+a.settingsOverlayNote(),
			strings.Join(restartOnly, ", "))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(dashboard.ConfigSaveResponse{Message: message, OK: true, RestartOnly: restartOnly})
		return
	}
	// A DB overlay (ADR-0019) still beats the just-saved file until its row
	// is deleted: say so, or the operator will believe the file won.
	a.dash.RenderConfigResult(w, r, true, "Saved and reloaded — effective configuration updated."+a.settingsOverlayNote())
}

// restartOnlyConfigKeys lists knobs that are snapshotted when the live
// clients are constructed at boot: a config save reloads the in-memory
// config, but those objects keep the values they were built with until the
// process restarts.
var restartOnlyConfigKeys = []string{
	"HTTP_READ_TIMEOUT",
	"DASHBOARD_ENABLED",
	"LISTEN_ADDR",
	"LOG_LEVEL",
	"LOG_FORMAT",
	"LOG_FILE",
}

// changedRestartOnlyKeys returns the subset of restartOnlyConfigKeys whose
// effective value changed between oldCfg and newCfg.
func changedRestartOnlyKeys(oldCfg, newCfg *config.Config) []string {
	oldKV := effectiveConfigKV(oldCfg)
	newKV := effectiveConfigKV(newCfg)
	var changed []string
	for _, k := range restartOnlyConfigKeys {
		if oldKV[k] != newKV[k] {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed
}

// parseEnvContent is a lenient dotenv parser: the dashboard's Client API Keys
// editor posts raw .env text, and we re-parse the SAME bytes just written to
// report which keys the process environment silently overrides. BOM, blank
// lines, comments, single/double quotes, and inline # comments are handled; export
// prefixes and interpolated vars (foo=$bar) are intentionally not resolved —
// a literal-of-a-variable is not an override worth reporting.
func parseEnvContent(data []byte) map[string]string {
	out := make(map[string]string)
	// Strip a leading UTF-8 BOM so the first key is not corrupted.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		value = strings.TrimSpace(value)
		quoted := false
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				value = value[1 : 1+end]
				quoted = true
			}
		}
		if !quoted {
			if idx := strings.IndexByte(value, '#'); idx >= 0 {
				value = strings.TrimSpace(value[:idx])
			}
		}
		out[key] = value
	}
	return out
}

// envOverrideKeys reports which keys in just-written .env content are
// silently overridden by the actual process environment (precedence
// env > .env > JSON). A key counts as overridden only when the environment
// value differs from the written value — or, for AUTH_TOKENS, simply when a
// real env var exists at all (presence wins regardless of emptiness under
// the config loader).
func envOverrideKeys(content []byte) []string {
	written := parseEnvContent(content)
	keys := make([]string, 0, len(written))
	for key, writtenVal := range written {
		envVal, ok := os.LookupEnv(key)
		if !ok {
			continue
		}
		envVal = strings.TrimSpace(envVal)
		writtenVal = strings.TrimSpace(writtenVal)
		switch {
		case key == "AUTH_TOKENS":
			// Presence wins even with an empty value; equality means the
			// written list landed and there is nothing to report.
			if envVal != writtenVal {
				keys = append(keys, key)
			}
		case envVal != "" && envVal != writtenVal:
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func effectiveConfigKV(cfg *config.Config) map[string]string {
	return map[string]string{
		"LISTEN_ADDR":             cfg.ListenAddr,
		"API_KEYS":                strconv.Itoa(len(cfg.APIKeys)),
		"ADMIN_TOKEN":             boolWord(cfg.AdminToken != ""),
		"HTTP_READ_TIMEOUT":       cfg.HTTPReadTimeout.String(),
		"LOG_FILE":                cfg.LogFile,
		"LOG_LEVEL":               cfg.LogLevel,
		"LOG_FORMAT":              cfg.LogFormat,
		"LOG_ACCESS":              strconv.FormatBool(cfg.LogAccess),
		"MODELS_ALLOW":            strings.Join(cfg.ModelsAllow, ","),
		"CORS_ALLOWED_ORIGIN":     cfg.CORSAllowedOrigin,
		"RATE_LIMIT_PER_IP":       strconv.FormatFloat(cfg.RateLimitPerIP, 'f', -1, 64),
		"RATE_LIMIT_BURST":        strconv.Itoa(cfg.RateLimitBurst),
		"DASHBOARD_ENABLED":       strconv.FormatBool(cfg.DashboardEnabled),
		"DASHBOARD_REQUIRE_LOGIN": strconv.FormatBool(cfg.DashboardRequireLogin),
		"DEVTOOLS_ENABLED":        strconv.FormatBool(cfg.DevToolsEnabled),
		"COMPRESS_PROMPT":         strconv.FormatBool(cfg.CompressPrompt),
		"CACHE_CONTROL_INJECTION": strconv.FormatBool(cfg.CacheControlInjection),
		"REASONING_IN_CONTENT":    cfg.ReasoningInContent,
	}
}

func boolWord(v bool) string {
	if v {
		return "set"
	}
	return "unset"
}

func changedConfigKeys(oldCfg, newCfg *config.Config) []string {
	oldKV := effectiveConfigKV(oldCfg)
	newKV := effectiveConfigKV(newCfg)
	var changed []string
	for k, v := range newKV {
		if oldKV[k] != v {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed
}
