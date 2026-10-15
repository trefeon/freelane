// Package doctor implements the -doctor mode: environment and configuration
// diagnostics for the keyless gateway. It checks what the surviving runtime
// actually consumes — that the config/env load validates, which .env file was
// read (or which candidates were searched), the resolved settings-DB path,
// and whether the listen address can be bound. Upstream reachability, egress
// region and pooled-token probes died with the Freebuff vendor
// (docs/decisions/freebuff-removal.md).
package doctor

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"freelane/backend/internal/config"

	history "freelane/backend/internal/store"
)

// envFileRow renders the .env line: the file the config load actually read,
// or the ordered candidates that were searched when none existed. A missing
// .env is a warning — an env-only deployment is legitimate, but "my settings
// are ignored" almost always means the operator expected a .env the process
// never read.
func envFileRow(envFile string) (line string, warn bool) {
	if envFile != "" {
		return fmt.Sprintf(".env file: %s", envFile), false
	}
	return fmt.Sprintf(".env file: none found (searched %s)", strings.Join(config.EnvFileCandidates(), ", ")), true
}

// dbPathRow renders the settings-store line: the resolved SQLite path (DB_PATH
// or the built-in default) plus a warning when its directory exists but
// cannot hold the file. A directory that does not exist yet is not a warning —
// the store creates it on first boot; a store that cannot open degrades the
// gateway to live-only rather than failing the boot.
func dbPathRow(path string) (line string, warn bool) {
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return fmt.Sprintf("Settings DB path: %s", path), false
	}
	fi, err := os.Stat(dir)
	switch {
	case err == nil && fi.IsDir():
		return fmt.Sprintf("Settings DB path: %s", path), false
	case err == nil:
		return fmt.Sprintf("Settings DB path: %s (%s exists but is not a directory)", path, dir), true
	case os.IsNotExist(err):
		return fmt.Sprintf("Settings DB path: %s (%s does not exist yet; created on first boot)", path, dir), false
	default:
		return fmt.Sprintf("Settings DB path: %s (%s is not usable: %v)", path, dir, err), true
	}
}

// doctorSummary renders the doctor's closing summary line.
func doctorSummary(passed, warnings, failed int) string {
	return fmt.Sprintf("\nSummary: %d passed, %d warnings, %d failed", passed, warnings, failed)
}

// Run drives the -doctor diagnostics and exits: 1 when any check failed, 0
// otherwise (warnings never fail the run).
func Run(configPath string) {
	fmt.Println("freelane doctor diagnostic tool")
	fmt.Println("=====================================")

	passed := 0
	warnings := 0
	failed := 0

	ok := func(msg string) {
		fmt.Printf("[ok] %s\n", msg)
		passed++
	}
	warn := func(msg string) {
		fmt.Printf("[!!] %s\n", msg)
		warnings++
	}
	fail := func(msg string) {
		fmt.Printf("[FAIL] %s\n", msg)
		failed++
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		fail(fmt.Sprintf("Config loading failed: %v", err))
		fmt.Println(doctorSummary(passed, warnings, failed))
		os.Exit(1)
	}
	ok("Configuration loaded & validated successfully")

	if line, isWarn := envFileRow(cfg.EnvFile); isWarn {
		warn(line)
	} else {
		ok(line)
	}

	if line, isWarn := dbPathRow(history.DBPathFromEnv()); isWarn {
		warn(line)
	} else {
		ok(line)
	}

	// Port availability: the one runtime resource a diagnostic run can claim
	// and release without side effects.
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		fail(fmt.Sprintf("Listen address %s is not available: %v", cfg.ListenAddr, err))
	} else {
		_ = ln.Close()
		ok(fmt.Sprintf("Listen address %s is available", cfg.ListenAddr))
	}

	fmt.Println(doctorSummary(passed, warnings, failed))
	if failed > 0 {
		os.Exit(1)
	}
	os.Exit(0)
}
