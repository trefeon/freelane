package doctor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"freelane/backend/internal/config"
	"freelane/backend/internal/testutil"
)

// TestEnvFileRow pins the .env line: a loaded file is named verbatim and
// passes, while a missing .env lists the searched candidates and warns (that
// is the line an operator with a silently ignored .env needs).
func TestEnvFileRow(t *testing.T) {
	line, warn := envFileRow(filepath.Join("etc", "freelane", ".env"))
	if warn {
		t.Errorf("loaded .env row = %q (warn=true), want no warning", line)
	}
	if !strings.Contains(line, filepath.Join("etc", "freelane", ".env")) {
		t.Errorf("loaded .env row %q does not name the file", line)
	}

	line, warn = envFileRow("")
	if !warn {
		t.Errorf("missing .env row = %q (warn=false), want a warning", line)
	}
	for _, cand := range config.EnvFileCandidates() {
		if !strings.Contains(line, cand) {
			t.Errorf("missing .env row %q does not list the searched candidate %q", line, cand)
		}
	}
}

// TestDBPathRow pins the settings-store line: an existing directory passes, a
// missing one is reported (the store creates it on first boot), and a path
// whose directory is a FILE cannot hold the DB and therefore warns.
func TestDBPathRow(t *testing.T) {
	dir := testutil.TempDir(t)

	line, warn := dbPathRow(filepath.Join(dir, "freelane.db"))
	if warn {
		t.Errorf("existing dir row = %q (warn=true), want no warning", line)
	}

	line, warn = dbPathRow(filepath.Join(dir, "nested", "freelane.db"))
	if warn {
		t.Errorf("missing dir row = %q (warn=true), want no warning (created on first boot)", line)
	}
	if !strings.Contains(line, "does not exist yet") {
		t.Errorf("missing dir row %q does not say the directory is created on first boot", line)
	}

	file := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	line, warn = dbPathRow(filepath.Join(file, "freelane.db"))
	if !warn || !strings.Contains(line, "not a directory") {
		t.Errorf("file-as-dir row = %q (warn=%v), want a warning naming the non-directory", line, warn)
	}

	if line, warn := dbPathRow("freelane.db"); warn {
		t.Errorf("bare filename row = %q (warn=true), want no warning", line)
	}
}

// TestDoctorSummary pins the doctor's closing summary format.
func TestDoctorSummary(t *testing.T) {
	if got := doctorSummary(3, 2, 1); got != "\nSummary: 3 passed, 2 warnings, 1 failed" {
		t.Errorf("doctorSummary = %q", got)
	}
	if got := doctorSummary(0, 0, 0); got != "\nSummary: 0 passed, 0 warnings, 0 failed" {
		t.Errorf("doctorSummary = %q", got)
	}
}

// TestRunDoctorBrokenConfigExits1 pins the doctor's config-failure path end to
// end: a missing config file prints "[FAIL] Config loading failed", a summary
// line, and exits 1 — before any other check runs (the path is fully
// hermetic: no network touch and no listen attempt). Run os.Exit(1)s, so it
// runs in a re-exec'd helper process.
func TestRunDoctorBrokenConfigExits1(t *testing.T) {
	if os.Getenv("GO_WANT_DOCTOR_HELPER") == "1" {
		testutil.UnsetConfigEnv(t)
		Run(filepath.Join(testutil.TempDir(t), "missing-config.json"))
		return // unreachable: Run os.Exit(1)s
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunDoctorBrokenConfigExits1$")
	cmd.Env = append(os.Environ(), "GO_WANT_DOCTOR_HELPER=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("helper exited 0, want 1\n%s", out)
		return
	}
	s := string(out)
	for _, want := range []string{
		"[FAIL] Config loading failed",
		"Summary: 0 passed, 0 warnings, 1 failed",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("doctor output missing %q:\n%s", want, s)
		}
	}
}
