// E2E subprocess smoke for the freelane serve binary: the real binary is
// built (go build, never `go test -c`), started against a temp-dir .env, its
// keyless surface is probed (/healthz + /v1/models), and it must drain
// gracefully on a shutdown signal. The pooled Freebuff e2e lanes (mock
// upstream, chat admission, -test-token probes, ops -setup/-update) died with
// the vendor; the surviving operator modes are covered by
// lifecycle_cmd_test.go and the per-package unit tests.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"freelane/backend/internal/testutil"
)

// --- shared E2E helpers ---

var (
	buildOnce sync.Once
	buildPath string
	buildErr  error
)

// moduleRoot walks up from the test working directory to the module root
// (the directory containing go.mod), so `go build ./backend/cmd/freelane`
// resolves regardless of where the test binary was launched from.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test working directory")
		}
		dir = parent
	}
}

// proxyBinary builds the real freelane binary once per test run and returns
// its path.
func proxyBinary(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode: e2e subprocess lane excluded; run `go test ./backend/...` for the full tier")
	}
	buildOnce.Do(func() {
		// Build outside %TEMP%: Windows AV scans %TEMP% aggressively and can
		// lock a freshly linked .exe, breaking the build. Prefer
		// os.UserCacheDir, falling back to a repo-ignored .testbin/ under
		// the module root (*.exe is gitignored).
		parent := ""
		if cache, err := os.UserCacheDir(); err == nil && cache != "" {
			candidate := filepath.Join(cache, "freelane-e2e")
			if err := os.MkdirAll(candidate, 0o755); err == nil {
				parent = candidate
			}
		}
		if parent == "" {
			parent = filepath.Join(moduleRoot(t), ".testbin")
			if err := os.MkdirAll(parent, 0o755); err != nil {
				buildErr = err
				return
			}
		}
		dir, err := os.MkdirTemp(parent, "freelane-e2e-build-*")
		if err != nil {
			buildErr = err
			return
		}
		name := "freelane"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		bin := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", bin, "./backend/cmd/freelane")
		cmd.Dir = moduleRoot(t)
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
			return
		}
		buildPath = bin
	})
	if buildErr != nil {
		t.Fatalf("build binary: %v", buildErr)
	}
	return buildPath
}

// proxyInDir copies the shared binary into dir (which becomes the subprocess
// working directory), so .env and the executable share one directory exactly
// like a real install. Returns the binary path.
func proxyInDir(t *testing.T, dir string) string {
	t.Helper()
	// Windows: Defender may hold a scan handle on the just-written exe,
	// leaving a locked stray that breaks TempDir's RemoveAll. Registered
	// here, the drain runs first (LIFO) while dir still exists.
	testutil.DrainStrayTempFiles(t, dir)
	name := "freelane"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst := filepath.Join(dir, name)
	data, err := os.ReadFile(proxyBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}

// e2eEnv returns the environment for a subprocess: the parent's environment
// minus every freelane config variable (a developer's exported
// ADMIN_TOKEN/API_KEYS/... must not leak into the child), plus the given
// KEY=VALUE overrides. For duplicate keys the later entry wins.
func e2eEnv(t *testing.T, overrides ...string) []string {
	t.Helper()
	testutil.UnsetConfigEnv(t)
	return append(os.Environ(), overrides...)
}

// freePort reserves a free loopback port and returns it. The listener is
// closed immediately; the tiny reuse race is standard for tests.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// eventually polls fn until it returns true or the deadline elapses.
// Delegates to testutil.WaitFor; kept as a wrapper so the e2e call sites
// that pass an explicit timeout keep their shape.
func eventually(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	testutil.WaitFor(t, timeout, fn, what)
}

// e2eHTTPClient returns a client that closes connections after every request
// so the proxy's graceful HTTP shutdown never waits on a parked keep-alive.
func e2eHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
		Timeout:   30 * time.Second,
	}
}

// startProcess launches cmd with captured stdout/stderr and registers a
// cleanup that kills the child if the test fails before a graceful exit.
func startProcess(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	prepareChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start process: %v", err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
}

// waitProcess waits for cmd to exit and returns its exit code, or fails the
// test when the process is still alive after timeout.
func waitProcess(t *testing.T, cmd *exec.Cmd, what string, timeout time.Duration) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			return 0
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		t.Fatalf("wait %s: %v", what, err)
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		t.Fatalf("%s did not exit within %s", what, timeout)
	}
	return -1
}

func writeDotenv(t *testing.T, dir string, kv map[string]string) {
	t.Helper()
	var sb strings.Builder
	for k, v := range kv {
		sb.WriteString(k)
		sb.WriteString("=")
		sb.WriteString(v)
		sb.WriteString("\n")
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func getBody(t *testing.T, client *http.Client, url string) (*http.Response, []byte) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	return resp, body
}

// shutdownAndExpectExit sends the graceful shutdown signal and requires the
// process to exit 0 within the drain budget.
func shutdownAndExpectExit(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := sendShutdownSignal(cmd); err != nil {
		t.Skipf("cannot generate shutdown signal (no console?): %v", err)
	}
	if code := waitProcess(t, cmd, "graceful shutdown", 40*time.Second); code != 0 {
		t.Fatalf("proxy exited %d after shutdown signal, want 0", code)
	}
}

// --- the serve smoke ---

// TestE2EServeSmoke is the whole surviving e2e contract: the real binary
// boots from a temp-dir .env, serves the keyless surface (a 200 /healthz
// reporting the built-in lane table, and a non-empty /v1/models list), and
// drains gracefully on a shutdown signal with the ordered lifecycle log.
func TestE2EServeSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode: e2e subprocess lane excluded; run `go test ./backend/...` for the full tier")
	}
	dir := t.TempDir()
	port := freePort(t)
	writeDotenv(t, dir, map[string]string{
		"LISTEN_ADDR":       fmt.Sprintf("127.0.0.1:%d", port),
		"ADMIN_TOKEN":       "123456",
		"DASHBOARD_ENABLED": "false",
		"DB_PATH":           filepath.Join(dir, "data", "freelane.db"),
	})
	bin := proxyInDir(t, dir)
	cmd := exec.Command(bin)
	cmd.Dir = dir
	cmd.Env = e2eEnv(t, "AUTO_DISCOVER_TOKEN=false")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	startProcess(t, cmd)

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := e2eHTTPClient()

	eventually(t, "healthz", 20*time.Second, func() bool {
		resp, err := client.Get(base + "/healthz")
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode == http.StatusOK
	})

	resp, body := getBody(t, client, base+"/healthz")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d: %s", resp.StatusCode, body)
	}
	var hz struct {
		Status string `json:"status"`
		Models int    `json:"models"`
	}
	if err := json.Unmarshal(body, &hz); err != nil {
		t.Fatalf("healthz is not JSON: %v: %s", err, body)
	}
	if hz.Status != "ok" {
		t.Errorf("healthz status = %q, want ok: %s", hz.Status, body)
	}
	// A binary that boots without its built-in lane table still answers 200
	// with zero models — the regression this assertion exists to catch.
	if hz.Models < 1 {
		t.Errorf("healthz models = %d, want the built-in lane table registered (>= 1)", hz.Models)
	}

	resp, body = getBody(t, client, base+"/v1/models")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models status = %d: %s", resp.StatusCode, body)
	}
	var list struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("/v1/models is not JSON: %v: %s", err, body)
	}
	if list.Object != "list" {
		t.Errorf("/v1/models object = %q, want list", list.Object)
	}
	if len(list.Data) < 1 {
		t.Fatalf("/v1/models listed no lane model: %s", body)
	}
	for _, row := range list.Data {
		if row.ID == "" {
			t.Errorf("/v1/models row without an id: %s", body)
		}
	}

	// Graceful shutdown: SIGINT (Ctrl+Break on Windows) → drain → exit 0.
	shutdownAndExpectExit(t, cmd)

	stderrText := stderr.String()
	stdoutText := stdout.String()
	// Log ordering: startup summary → shutting down → shutdown complete.
	iStart := strings.Index(stderrText, `msg="freelane starting"`)
	iShut := strings.Index(stderrText, `msg="shutting down"`)
	iDone := strings.Index(stderrText, `msg="shutdown complete"`)
	if iStart < 0 || iShut < 0 || iDone < 0 || iStart >= iShut || iShut >= iDone {
		t.Errorf("stderr missing or misordered lifecycle logs (start=%d shut=%d done=%d); stderr:\n%s", iStart, iShut, iDone, stderrText)
	}
	// The interactive banner must be suppressed: stderr is piped, so
	// stderrIsCharDevice() is false and the banner must not be emitted.
	for _, out := range []string{stderrText, stdoutText} {
		if strings.Contains(out, "is running!") || strings.Contains(out, "Press Ctrl+C") {
			t.Errorf("interactive startup banner leaked into piped output:\n%s", out)
		}
	}
}
