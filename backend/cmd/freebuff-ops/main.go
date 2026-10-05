// Command freebuff-ops is the operator one-off companion to the
// freebuff-proxy serve binary: interactive client setup, self-update,
// OS service registration, and single-token re-authentication. These
// modes never serve traffic; the default serve path (gateway + dashboard)
// lives in backend/cmd/freebuff-proxy and does not link these packages.
package main

import (
	"flag"
	"fmt"
	"freebuff-proxy/backend/internal/cli"
	"freebuff-proxy/backend/internal/cli/refreshtoken"
	"freebuff-proxy/backend/internal/cli/service"
	"freebuff-proxy/backend/internal/cli/setup"
	"freebuff-proxy/backend/internal/cli/update"
	"os"
)

// version is injected at build time by GoReleaser (-ldflags -X main.version=...).
// When building without GoReleaser it stays "dev".
var version = "dev"

func main() {
	configPath := flag.String("config", "", "path to an optional JSON config file (keys mirror env names)")
	showVersion := flag.Bool("version", false, "print version and exit")
	showUpdate := flag.Bool("update", false, "check for and download the latest release update")
	showSetup := flag.Bool("setup", false, "run interactive client configuration helper (writes client files)")
	installService := flag.Bool("install-service", false, "register the current binary as a background service and start it (Task Scheduler / systemd --user / launchd)")
	uninstallService := flag.Bool("uninstall-service", false, "stop and unregister the background service")
	serviceStatus := flag.Bool("service-status", false, "check whether the background service is registered and running (exit 0 registered, 1 not)")
	autoYes := flag.Bool("yes", false, "auto-confirm prompts during setup (headless-only modifier for -setup and -refresh-token)")
	refreshToken := flag.Int("refresh-token", -1, "re-authenticate token #N in .env via the headless login flow and exit (interactive: start, print login URL, poll; with -yes and GITHUB_USER/GITHUB_PASSWORD/GITHUB_TOTP set: protocol login)")
	flag.Parse()

	if w := cli.ModeFlagsExclusiveWarning(*showUpdate, *showSetup, *installService, *uninstallService, *serviceStatus, *refreshToken >= 0); w != "" {
		fmt.Fprintln(os.Stderr, w)
	}

	if *showVersion {
		fmt.Println("freebuff-ops", version)
		os.Exit(0)
	}
	if *refreshToken >= 0 {
		refreshtoken.Run(*configPath, *refreshToken, *autoYes)
	}
	if *showUpdate {
		update.Run(version)
	}
	if *showSetup {
		setup.Run(*autoYes)
	}
	if *installService {
		service.Install()
	}
	if *uninstallService {
		service.Uninstall()
	}
	if *serviceStatus {
		service.Status()
	}

	flag.Usage()
	os.Exit(2)
}
