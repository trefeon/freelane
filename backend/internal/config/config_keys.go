package config

// config_keys.go - raw key declarations, split from config.go (Wave C revamp):
// the rawConfig key mirror, the lenient list/map JSON shapes, and the
// built-in defaults. The load precedence pipeline lives in config_load.go.

import (
	"encoding/json"
	"fmt"
	"strings"
)

// rawConfig mirrors the JSON file / env keys as strings so that parsing and
// validation happen once, after all overrides are applied.
type rawConfig struct {
	ListenAddr            string          `json:"LISTEN_ADDR"`
	HTTPReadTimeout       string          `json:"HTTP_READ_TIMEOUT"`
	APIKeys               []string        `json:"API_KEYS"`
	AdminToken            string          `json:"ADMIN_TOKEN"`
	DevToolsEnabled       bool            `json:"DEVTOOLS_ENABLED"`
	LogFile               string          `json:"LOG_FILE"`
	LogLevel              string          `json:"LOG_LEVEL"`
	LogFormat             string          `json:"LOG_FORMAT"`
	LogAccess             bool            `json:"LOG_ACCESS"`
	ModelsAllow           modelsAllowList `json:"MODELS_ALLOW"`
	CORSAllowedOrigin     string          `json:"CORS_ALLOWED_ORIGIN"`
	RateLimitPerIP        *float64        `json:"RATE_LIMIT_PER_IP"`
	RateLimitBurst        *int            `json:"RATE_LIMIT_BURST"`
	DashboardEnabled      bool            `json:"DASHBOARD_ENABLED"`
	CompressPrompt        string          `json:"COMPRESS_PROMPT"`
	CacheControlInjection string          `json:"CACHE_CONTROL_INJECTION"`
	ReasoningInContent    string          `json:"REASONING_IN_CONTENT"`
	// DashboardRequireLogin records DASHBOARD_REQUIRE_LOGIN (default true).
	DashboardRequireLogin bool `json:"DASHBOARD_REQUIRE_LOGIN"`
}

// modelsAllowList is the raw MODELS_ALLOW value. The README documents list
// values as comma-separated in env and arrays in JSON, but operators write
// JSON configs by hand — accepting a plain comma-separated string here too
// avoids a hard parse error for the most natural single-value form. Both
// shapes are normalized to a comma-separated string; Config.ModelsAllow
// parses it with splitList in Load.
type modelsAllowList string

func (m *modelsAllowList) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*m = modelsAllowList(s)
		return nil
	}
	var arr []string
	if err := json.Unmarshal(data, &arr); err != nil {
		return fmt.Errorf("MODELS_ALLOW must be a comma-separated string or an array of strings, got: %s", data)
	}
	*m = modelsAllowList(strings.Join(arr, ","))
	return nil
}

// defaultRawConfig returns the raw defaults every load source layers over.
func defaultRawConfig() rawConfig {
	return rawConfig{
		ListenAddr:            "127.0.0.1:3457", // loopback by default (PRD §3); containers set LISTEN_ADDR=:3457
		HTTPReadTimeout:       "60s",            // client request-body read timeout; 0 disables
		DashboardEnabled:      true,             // dashboard on by default; set DASHBOARD_ENABLED=false to disable
		DashboardRequireLogin: true,             // require login on by default; set DASHBOARD_REQUIRE_LOGIN=false to disable
		LogAccess:             true,             // per-request access lines on by default; LOG_ACCESS=false disables them
		DevToolsEnabled:       false,
		CORSAllowedOrigin:     "*", // browser clients reach /v1/* cross-origin by default
	}
}
