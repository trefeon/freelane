package main

import (
	"flag"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestVersionFlagPrintsVersion re-executes the test binary with -version
// (main() os.Exit's, so it cannot run in-process) and pins the output:
// "freelane <version>" on stdout, exit 0.
func TestVersionFlagPrintsVersion(t *testing.T) {
	if os.Getenv("GO_WANT_VERSION_HELPER") == "1" {
		// Re-executed: the test framework already consumed -test.* flags on
		// the global flag set, so swap in a fresh set before running main.
		flag.CommandLine = flag.NewFlagSet("freelane", flag.ExitOnError)
		os.Args = []string{"freelane", "-version"}
		main()
		return // unreachable: main os.Exit(0)s
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestVersionFlagPrintsVersion$")
	cmd.Env = append(os.Environ(), "GO_WANT_VERSION_HELPER=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper exited with error: %v\n%s", err, out)
	}
	if want := "freelane " + version; !strings.Contains(string(out), want) {
		t.Errorf("output %q missing %q", out, want)
	}
}
