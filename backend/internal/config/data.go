package config

// Effective-config rendering for the dashboard: one owner for
// the key -> display-value mapping and the .env template served as config
// env_content when no .env file exists. Secret classification comes from
// the catalog; the few value shapes (counts, boolWord) stay here so every
// consumer renders identically.

import (
	"fmt"
	"strconv"
	"strings"
)

// DataEntry is one effective-config key rendered for the dashboard.
type DataEntry struct {
	Key    string
	Value  string
	Secret bool
}

// Data returns the effective configuration as a key map in catalog order:
// secret classification is the catalog's, value shapes are the canonical
// renderings (secret counts / set-unset words / duration strings). Keys the
// Config has no field for render as their catalog default or "".
func (c *Config) Data() []DataEntry {
	out := make([]DataEntry, 0, len(Catalog()))
	for _, def := range Catalog() {
		val, valueIsSecret := renderKey(c, def.Key)
		out = append(out, DataEntry{
			Key:    def.Key,
			Value:  val,
			Secret: def.Secret || valueIsSecret,
		})
	}
	return out
}

// renderKey maps one config key to its canonical display value.
func renderKey(c *Config, key string) (val string, valueIsSecret bool) {
	switch key {
	case "LISTEN_ADDR":
		return c.ListenAddr, false
	case "API_KEYS":
		return fmt.Sprintf("%d key(s)", len(c.APIKeys)), true
	case "ADMIN_TOKEN":
		return boolWord(c.AdminToken != ""), true
	case "HTTP_READ_TIMEOUT":
		return c.HTTPReadTimeout.String(), false
	case "LOG_FILE":
		return c.LogFile, false
	case "LOG_LEVEL":
		// Unset renders the effective default (debug): the boot logger
		// falls back to debug, so Effective agrees with the running
		// process instead of showing a blank row.
		if c.LogLevel == "" {
			return "debug", false
		}
		return c.LogLevel, false
	case "LOG_FORMAT":
		return c.LogFormat, false
	case "LOG_ACCESS":
		return strconv.FormatBool(c.LogAccess), false
	case "DASHBOARD_ENABLED":
		return strconv.FormatBool(c.DashboardEnabled), false
	case "DASHBOARD_REQUIRE_LOGIN":
		return strconv.FormatBool(c.DashboardRequireLogin), false
	case "DEVTOOLS_ENABLED":
		return strconv.FormatBool(c.DevToolsEnabled), false
	case "MODELS_ALLOW":
		return strings.Join(c.ModelsAllow, ","), false
	case "CORS_ALLOWED_ORIGIN":
		return c.CORSAllowedOrigin, false
	case "RATE_LIMIT_PER_IP":
		return strconv.FormatFloat(c.RateLimitPerIP, 'f', -1, 64), false
	case "RATE_LIMIT_BURST":
		return strconv.Itoa(c.RateLimitBurst), false
	case "COMPRESS_PROMPT":
		return strconv.FormatBool(c.CompressPrompt), false
	case "CACHE_CONTROL_INJECTION":
		return strconv.FormatBool(c.CacheControlInjection), false
	case "REASONING_IN_CONTENT":
		return c.ReasoningInContent, false
	case "ADMIN_FORCE_SECURE_COOKIES":
		return strconv.FormatBool(effectiveAdminForceSecureCookies()), false
	default:
		// A catalog key with no Config field (a documented env-only key
		// not yet wired into Config): fall back to the catalog default so
		// the dashboard never silently shows an empty row.
		return defaultFor(key), false
	}
}

func defaultFor(key string) string {
	for _, def := range Catalog() {
		if def.Key == key {
			return def.Default
		}
	}
	return ""
}

// boolWord is the canonical set/unset wording for presence-sensitive keys.
func boolWord(v bool) string {
	if v {
		return "set"
	}
	return "unset"
}

// DefaultEnvTemplate generates the commented .env template served as the
// config payload's env_content when no .env file exists (a fresh install
// reads it instead of an empty document): every non-hidden key (secret keys
// included, so a fresh install still sees API_KEYS) appears
// commented-out with its default, in catalog order.
func DefaultEnvTemplate() string {
	var b strings.Builder
	b.WriteString("# freelane configuration (.env)\n")
	b.WriteString("# Keys mirror the environment variables; leave commented to keep the default.\n")
	b.WriteString("# See the README and docs/guides for the full reference.\n\n")
	for _, def := range Catalog() {
		if def.Hidden && !def.Secret {
			continue
		}
		b.WriteString("#" + def.Key + "=" + def.Default + "\n")
	}
	return b.String()
}
