// Command freebuff-proxy is the freebuff-proxy bridge entrypoint. It parses
// the CLI flags, then dispatches to the serve mode or the diagnostic modes:
// the per-mode logic lives in backend/internal/cli/doctor (diagnostics,
// token test, token validation), backend/internal/cli/port, and the cli
// package (default serve). Operator one-offs (setup/update/service/
// refresh-token) live in backend/cmd/freebuff-ops and are not linked here,
// keeping the serving binary free of interactive/installer code. Each mode
// preserves its own exit code; main.go stays a thin flag parser + os.Exit
// mapper.
package main

import (
	"flag"
	"fmt"
	"freebuff-proxy/backend/internal/cli"
	"freebuff-proxy/backend/internal/cli/doctor"
	"os"
)

// version is injected at build time by GoReleaser (-ldflags -X main.version=...).
// When building without GoReleaser it stays "dev".
var version = "dev"

// tokenListFlag is a tri-state flag value for -validate-tokens: the flag
// package parses a bare "-validate-tokens" as Set("true") (validate the
// configured tokens), "-validate-tokens=tok1,tok2" as the override list,
// and "-validate-tokens=false" as the off switch (bool-flag semantics).
type tokenListFlag struct {
	set   bool
	value string
}

func (f *tokenListFlag) String() string { return f.value }

func (f *tokenListFlag) Set(s string) error {
	f.set = true
	f.value = s
	return nil
}

// IsBoolFlag lets -validate-tokens be passed with no value, like the other
// mode flags, while Set still accepts the comma-separated override.
func (f *tokenListFlag) IsBoolFlag() bool { return true }

// printGroupedHelp renders --help dashboard-first: serve flags up top, then
func printGroupedHelp() {
	fmt.Fprintln(os.Stderr, "Usage: freebuff-proxy [flags]")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Daily management lives in the dashboard (/admin). Operator one-offs")
	fmt.Fprintln(os.Stderr, "(setup, update, service install, token refresh) live in freebuff-ops.")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Serve (default, no flag runs the proxy):")
	printHelpFlag("config")
	printHelpFlag("v")
	printHelpFlag("version")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Advanced (headless-only; dashboard twin noted per flag):")
	printHelpFlag("doctor")
	printHelpFlag("test-token")
	printHelpFlag("validate-tokens")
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
	testToken := flag.Bool("test-token", false, "probe the first configured token with a zero-cost GET probe (no session consumed) and exit 0/1. Dashboard: Pool page per-token Test plus POST /admin/tokens/test-all on a running server")
	validateTokens := &tokenListFlag{}
	flag.Var(validateTokens, "validate-tokens", "validate every configured token with non-mutating upstream probes, print a health report, and exit 0 (healthy) / 1 (banned, invalid, or disposable mailbox) / 2 (config error); a comma-separated list overrides AUTH_TOKENS (-validate-tokens=tok1,tok2). Dashboard: POST /admin/tokens/test-all on a running server")
	flag.Usage = printGroupedHelp
	flag.Parse()
	if w := cli.ModeFlagsExclusiveWarning(*showDoctor, *testToken, validateTokens.set); w != "" {
		fmt.Fprintln(os.Stderr, w)
	}

	if *showVersion {
		fmt.Println("freebuff-proxy", version)
		os.Exit(0)
	}
	if *testToken {
		doctor.RunTokenTest(*configPath)
	}
	if validateTokens.set && validateTokens.value != "false" {
		// Bare -validate-tokens (flag parses it as Set("true")) probes the
		// configured AUTH_TOKENS; -validate-tokens=tok1,tok2 probes the
		// override list. Both paths run RunValidateTokens and exit there.
		override := ""
		if v := validateTokens.value; v != "" && v != "true" {
			override = v
		}
		doctor.RunValidateTokens(*configPath, override)
	}
	if *showDoctor {
		doctor.Run(*configPath)
	}

	os.Exit(cli.Serve(*configPath, *verbose, version))
}
