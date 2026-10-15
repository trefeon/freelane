// Package cli implements the freelane serve mode (the default when no
// subcommand flag is set): config loading, log construction, the built-in
// keyless lane table, the HTTP server, and graceful drain on shutdown.
//
// The pooled Freebuff side was excised with the Freebuff-removal workstream
// (docs/decisions/freebuff-removal.md): there are no upstream clients, no
// sessions, no runs and no pool here anymore — a request is served by the
// lane its model id names, or it is refused.
package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"
	_ "time/tzdata"

	// Embed the IANA tzdata so minimal images (alpine:3.20 has no
	// /usr/share/zoneinfo) and Windows hosts without the timezone registry
	// entries keep exact zone math. Without this, zone lookups fall back to
	// UTC.
	"freelane/backend/internal/cli/port"
	"freelane/backend/internal/config"
	"freelane/backend/internal/lanes"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/server"
	"freelane/backend/internal/telemetry"
	"freelane/backend/internal/updatecheck"

	history "freelane/backend/internal/store"
)

// Serve runs the default serve mode: load config, construct the logger,
// install the built-in keyless lane table, serve HTTP, and drain gracefully
// on a shutdown signal. It returns the process exit code (0 normal, 1
// server failure); the caller maps it to os.Exit.
func Serve(configPath string, verbose bool, version string) int {
	// DB settings overlay (ADR-0019): the store opens BEFORE the first Load
	// so UI-persisted knobs apply from boot (env > db > file > default).
	// DB_PATH resolves from the process environment alone, so no config is
	// needed to open it; a failure only warns (live-only).
	var histStore *history.Store
	var bootOverlay map[string]string
	bootMigrate := history.MigrateStatus{Applied: []int{}}
	{
		dbPath := history.DBPathFromEnv()
		if st, ms, err := history.OpenWithStatus(dbPath); err != nil {
			fmt.Fprintln(os.Stderr, "freelane: settings store unavailable; running live-only:", err)
		} else {
			histStore = st
			bootMigrate = ms
			if rows, err := st.ListSettings(); err != nil {
				fmt.Fprintln(os.Stderr, "freelane: settings overlay unreadable; running on file/env:", err)
			} else if ov := config.OverlayFromRows(rows); len(ov) > 0 {
				bootOverlay = ov
				fmt.Fprintln(os.Stderr, "freelane: applying", len(ov), "DB setting override(s)")
			}
		}
	}

	cfg, err := config.LoadOpts(configPath, config.LoadOptions{Overlay: bootOverlay})
	if err != nil {
		fmt.Fprintln(os.Stderr, "freelane: invalid config:", err)
		holdForExitIfConsole()
		return 1
	}

	// Effective log level: LOG_LEVEL config wins, else -v → debug, else debug
	// (release builds default to debug so error reports carry context).
	level := resolveLogLevel(cfg.LogLevel, verbose, version)
	logger := telemetry.New(level, cfg.LogFile, cfg.LogFormat)
	// The dashboard log viewer reads from an in-memory ring that mirrors
	// every record the process logger emits (no log file or docker needed).
	// Ring capacity is hardcoded to 500.
	logringHandler := logring.NewHandler(logger.Handler(), 500)
	logger = slog.New(logringHandler)
	slog.SetDefault(logger)

	// The proxy reads the resolved .env: ./.env in the working directory
	// wins; otherwise the platform config dir is tried. Log the absolute
	// path used, and warn when a .env sitting next to the executable is
	// silently ignored — that is the usual reason config "seems to vanish"
	// under a non-interactive launcher (Task Scheduler, shortcuts, services).
	envFile := cfg.EnvFile
	if envFile != "" {
		if abs, err := filepath.Abs(envFile); err == nil {
			envFile = abs
		}
	}
	logger.Info("config loaded", "env_file", envFile, "config_file", configPath)
	if cfg.EnvFile == "" {
		if cwd, err := os.Getwd(); err == nil {
			exe, exeErr := os.Executable()
			if exeErr == nil {
				if p := ignoredExeAdjacentEnv(cwd, exe); p != "" {
					logger.Warn("found .env next to the executable, but no .env candidate exists in the config search path — that file is NOT applied",
						"cwd", cwd, "exe_dir", filepath.Dir(exe))
				}
			}
		}
	} else if cwd, err := os.Getwd(); err == nil {
		exe, exeErr := os.Executable()
		if exeErr == nil {
			if p := ignoredExeAdjacentEnv(cwd, exe); p != "" {
				logger.Warn("found .env next to the executable, but the config search resolved a different .env — that file is NOT applied",
					"cwd", cwd, "exe_dir", filepath.Dir(exe), "env_file", envFile)
			}
		}
	}

	// Boot smart migration: the store open above ran the pending goose chain
	// for the detected data generation; the env-to-DB import below runs when
	// the marker row is missing and no-ops once it is present, so a marked,
	// latest-version boot performs zero writes. Key names and counts log
	// here, never values.
	envImported := 0
	migrateFailed := false
	if histStore != nil {
		if n, err := migrateEnvToDB(histStore, cfg); err != nil {
			migrateFailed = true
			logger.Warn("env-to-DB migration failed; running on file/env/overlay", "err", err)
		} else {
			envImported = n
			if n > 0 {
				logger.Info("migrated env config to DB overlay", "keys", n, "marker", config.MigrationMarkerRow)
			}
		}
		for _, v := range bootMigrate.Applied {
			logger.Info("store migration applied", "version", v, "from_version", bootMigrate.FromVersion, "to_version", bootMigrate.ToVersion)
		}
		logger.Info("smart migrate complete",
			"from_version", bootMigrate.FromVersion,
			"to_version", bootMigrate.ToVersion,
			"store_applied", bootMigrate.Applied,
			"fresh", bootMigrate.Fresh,
			"env_imported", envImported,
			"noop", !migrateFailed && bootMigrate.Noop && envImported == 0)
	}

	// Keyless lanes (ADR docs/decisions/keyless-lanes.md; ledger
	// devdocs/plans/keyless-lanes/kilo.md): the built-in lane table ships
	// with the gateway. A malformed built-in is a programmer error, so it
	// aborts boot instead of silently serving a shortened catalog.
	laneReg, err := lanes.Builtins()
	if err != nil {
		logger.Error("failed to build keyless lane table", "err", err)
		holdForExitIfConsole()
		return 1
	}

	if histStore != nil {
		logger.Info("dashboard history enabled", "file", history.DBPathFromEnv())
	}

	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()

	serverOpts := []server.Option{server.WithLanes(laneReg)}
	// Dashboard history (ADR-0016): nil-safe, live-only views when unset.
	serverOpts = append(serverOpts, server.WithHistory(histStore))
	// Issue #50b: release update indicator — the dashboard badge compares
	// the running version against the latest GitHub release (6h cache).
	serverOpts = append(serverOpts, server.WithVersion(version, updatecheck.New(updatecheck.DefaultRepo, nil)))

	srv := server.New(&cfg, logger, logringHandler, configPath, serverOpts...)
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       cfg.HTTPReadTimeout,
		// IdleTimeout closes keep-alive connections that have been idle for
		// two minutes, bounding goroutines parked on dead clients.
		IdleTimeout: 120 * time.Second,
		// WriteTimeout is deliberately unset (0): /v1/chat/completions
		// streams SSE responses that can legitimately outlive any fixed
		// write budget.
	}

	// Startup summary — no secret values are logged, only counts.
	logger.Info("freelane starting",
		"version", version,
		"listen_addr", cfg.ListenAddr,
		"lanes", laneReg.Len(),
		"lane_models", len(laneReg.Models()),
		"api_keys", len(cfg.APIKeys),
		"log_level", logLevelDisplay(level),
		"verbose", verbose,
		"dashboard_enabled", cfg.DashboardEnabled,
	)
	// Warn loudly if the dashboard is running with the factory default password ("123456").
	if cfg.DashboardEnabled && cfg.IsDefaultAdminToken() {
		logger.Warn("ADMIN_TOKEN is using default password ('123456') — change it immediately in dashboard settings or .env to secure this instance")
	}
	if w := adminTokenCleartextWarning(cfg.AdminToken, cfg.ListenAddr); w != "" {
		logger.Warn(w)
	}
	if w := openAPIWarning(cfg.APIKeys, cfg.ListenAddr); w != "" {
		logger.Warn(w)
	}
	logger.Info("listening", "addr", cfg.ListenAddr)

	// Human-readable startup banner for interactive terminals. Suppressed
	// when stderr is piped (containers, log files, systemd) -- detected by
	// checking if the output is a character device (terminal).
	if stderrIsCharDevice() {
		mode := fmt.Sprintf("keyless lanes (%d models)", len(laneReg.Models()))
		fmt.Fprintf(os.Stderr, "\n"+
			"  freelane %s is running!\n"+
			"\n"+
			"  API endpoint:  http://%s/v1\n"+
			"  Health check:  http://%s/healthz\n"+
			"  Models:        http://%s/v1/models\n"+
			"  Mode:          %s\n"+
			"\n"+
			"  Quick test:\n"+
			"    curl http://%s/healthz\n"+
			"\n"+
			"  Press Ctrl+C to stop.\n\n",
			version, cfg.ListenAddr, cfg.ListenAddr, cfg.ListenAddr, mode, cfg.ListenAddr,
		)
	}

	// Serve until the server fails or a shutdown signal arrives.
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.ListenAndServe()
	}()

	// A bind failure (port already in use) is the most common startup
	// error and the one that looks like "cannot open" when the EXE is
	// double-clicked: print a prominent hint naming the offender before
	// draining. Any server failure exits non-zero so scripts/health checks
	// can tell the process did not come up.
	exitCode := 0
	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			if port.IsPortInUse(err) {
				printPortInUseHint(cfg.ListenAddr, err)
			} else {
				logger.Error("http server failed", "err", err)
			}
			exitCode = 1
			stop()
		}
	case <-ctx.Done():
	}

	// Graceful drain: stop accepting new requests first, then flush the
	// history spill consumer and release the SQLite handle.
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http server shutdown incomplete", "err", err)
	}
	if err := srv.Close(); err != nil {
		logger.Warn("history store close failed", "err", err)
	}
	logger.Info("shutdown complete")
	return exitCode
}

// migrateEnvToDB is the env-to-DB migration: the first boot whose settings
// table lacks the marker row imports every effective knob (process env wins
// over the .env file over JSON -config over defaults — the cfg passed in is
// already resolved in that precedence by LoadOpts) into config: overlay rows,
// then sets the marker. It returns the imported row count; a present marker
// (or a nil store) is a no-op returning 0. A failure before the marker is
// set retries on the next boot: half-imported rows are harmless because the
// same effective values re-export identically, and explicit process env keeps
// winning over every row at runtime.
func migrateEnvToDB(st *history.Store, cfg config.Config) (int, error) {
	if st == nil {
		return 0, nil
	}
	if _, ok, err := st.GetSetting(config.MigrationMarkerRow); err != nil {
		return 0, err
	} else if ok {
		return 0, nil
	}
	rows := config.EffectiveOverlayMap(cfg)
	for _, def := range config.Catalog() {
		if err := st.SetSetting(config.OverlayRowKey(def.Key), rows[def.Key]); err != nil {
			return 0, err
		}
	}
	if err := st.SetSetting(config.MigrationMarkerRow, config.MigrationMarkerValue); err != nil {
		return 0, err
	}
	return len(rows), nil
}
