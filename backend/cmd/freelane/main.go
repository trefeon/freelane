// Command freelane is the freelane bridge entrypoint. It parses the CLI
// flags, then dispatches to the serve mode or the diagnostic mode: the
// per-mode logic lives in backend/internal/cli/doctor and the cli package
// (default serve). Operator one-offs (setup/update/service) live in
// backend/cmd/freelane-ops and are not linked here, keeping the serving
// binary free of interactive/installer code. Each mode preserves its own exit
// code; main.go stays a thin flag parser + os.Exit mapper.
package main

import (
	"flag"
	"fmt"
	"freelane/backend/internal/cli"
	"freelane/backend/internal/cli/doctor"
	"os"
)

// version is injected at build time by GoReleaser (-ldflags -X main.version=...).
// When building without GoReleaser it stays "dev".
var version = "dev"

// printGroupedHelp renders --help dashboard-first: serve flags up top, then
// the headless-only diagnostics.
func printGroupedHelp() {
	fmt.Fprintln(os.Stderr, "Usage: freelane [flags]")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Daily management lives in the dashboard (/admin). Operator one-offs")
	fmt.Fprintln(os.Stderr, "(setup, update, service install) live in freelane-ops.")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Serve (default, no flag runs the proxy):")
	printHelpFlag("config")
	printHelpFlag("v")
	printHelpFlag("version")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Advanced (headless-only; dashboard twin noted per flag):")
	printHelpFlag("doctor")
}

// printHelpFlag prints one registered flag in the same shape as the standard
// flag package (placeholder plus usage line). The usage strings carry the
// dashboard twin, so the grouping here only orders them.
func printHelpFlag(name string) {
	f := flag.Lookup(name)
	if f == nil {
		return
	}
	placeholder, usage := flag.UnquoteUsage(f)
	if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
		placeholder = ""
	}
	if placeholder != "" {
		fmt.Fprintf(os.Stderr, "  -%s %s\n    \t%s\n", f.Name, placeholder, usage)
		return
	}
	fmt.Fprintf(os.Stderr, "  -%s\n    \t%s\n", f.Name, usage)
}

func main() {
	configPath := flag.String("config", "", "path to an optional JSON config file (keys mirror env names). Dashboard: Settings page; apply with POST /admin/reload")
	verbose := flag.Bool("v", false, "verbose (debug) logging. Dashboard: Logs viewer plus the Settings log level")
	showVersion := flag.Bool("version", false, "print version and exit. Dashboard: Overview status line shows the same version")
	showDoctor := flag.Bool("doctor", false, "run environment and configuration diagnostics. Dashboard: POST /admin/diag covers the same checks on a running server")
	flag.Usage = printGroupedHelp
	flag.Parse()

	if *showVersion {
		fmt.Println("freelane", version)
		os.Exit(0)
	}
	if *showDoctor {
		doctor.Run(*configPath)
	}

	os.Exit(cli.Serve(*configPath, *verbose, version))
}
