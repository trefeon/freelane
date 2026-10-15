package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
)

// Validate checks the resolved configuration. It must be called before use.
// Includes actionable fix suggestions for common misconfigurations (#16).
func (c Config) Validate() error {
	switch {
	case c.ListenAddr == "":
		return errors.New("LISTEN_ADDR cannot be empty")
	case !strings.Contains(c.ListenAddr, ":"):
		return fmt.Errorf("LISTEN_ADDR %q missing port separator ':' (did you mean '127.0.0.1:3457' or ':3457'?)", c.ListenAddr)
	case c.HTTPReadTimeout < 0:
		return errors.New("HTTP_READ_TIMEOUT cannot be negative (0 disables the read timeout)")
	case math.IsNaN(c.RateLimitPerIP) || math.IsInf(c.RateLimitPerIP, 0):
		return errors.New("RATE_LIMIT_PER_IP must be a finite number (requests/second, 0 disables)")
	case c.RateLimitPerIP < 0:
		return errors.New("RATE_LIMIT_PER_IP cannot be negative")
	case c.RateLimitBurst < 0:
		return errors.New("RATE_LIMIT_BURST cannot be negative")
	}
	// Saved pool/upstream values from an older build (AUTH_TOKENS,
	// SAFE_MODE, WEBHOOK_URL, upstream/lane knobs, ...) are
	// tolerated as unknown keys and ignored, so there is nothing to validate.

	if c.LogLevel != "" {
		if _, ok := ParseLevel(c.LogLevel); !ok {
			return fmt.Errorf("LOG_LEVEL %q must be one of: debug, info, warn, error, trace", c.LogLevel)
		}
	}
	switch c.LogFormat {
	case "", "text", "json":
		// "" never survives Load (it defaults to "text"), accepted for
		// direct Config construction.
	default:
		return fmt.Errorf("LOG_FORMAT %q must be one of: text, json", c.LogFormat)
	}

	_, portStr, err := net.SplitHostPort(c.ListenAddr)
	if err != nil {
		return fmt.Errorf("LISTEN_ADDR %q is invalid: %w", c.ListenAddr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("LISTEN_ADDR %q has invalid port %q (must be an integer in 1-65535)", c.ListenAddr, portStr)
	}

	return nil
}
