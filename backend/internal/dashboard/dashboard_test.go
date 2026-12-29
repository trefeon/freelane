package dashboard_test

import (
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"freelane/backend/internal/config"
	"freelane/backend/internal/dashboard"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/testutil"
)

// newPageServer builds a dashboard over the given log ring and mounts the
// named view model (defaults to "logs").
func newPageServer(t *testing.T, withRing bool, page ...string) *httptest.Server {
	t.Helper()
	name := "logs"
	if len(page) > 0 && page[0] != "" {
		name = page[0]
	}
	cfg := &config.Config{
		ListenAddr: "127.0.0.1:3457",
	}
	var ring *logring.Handler
	if withRing {
		ring = logring.NewHandler(slog.NewTextHandler(io.Discard, nil), 100)
		slog.New(ring).Info("hello ring", "k", "v")
	}
	d := dashboard.New(func() *config.Config { return cfg }, slog.Default(), ring)
	ts := httptest.NewServer(d.APIHandler(name))
	t.Cleanup(ts.Close)
	return ts
}

func mustReadAll(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLoginPageRendersError(t *testing.T) {
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, nil, nil)
	rec := httptest.NewRecorder()
	d.RenderLogin(rec, httptest.NewRequest(http.MethodGet, "/admin/login", nil), "Invalid admin token.")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	var data map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["message"] != "Invalid admin token." {
		t.Errorf("message = %v, want 'Invalid admin token.'", data["message"])
	}
}

func TestLogsPageWithRing(t *testing.T) {
	ts := newPageServer(t, true)
	resp, err := http.Get(ts.URL + "/logs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body := string(mustReadAll(t, resp))
	var data map[string]any
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["enabled"] != true {
		t.Error("logs page should report ring as enabled")
	}
}

func TestLogsPageWithoutRing(t *testing.T) {
	ts := newPageServer(t, false)
	resp, err := http.Get(ts.URL + "/logs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body := string(mustReadAll(t, resp))
	var data map[string]any
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["enabled"] != false {
		t.Error("logs page should report the ring as disabled")
	}
}

// TestLogsPageFilters pins the T19 filter row: ?level and ?msg (substring,
// case-insensitive) render only matching rows.
func TestLogsPageFilters(t *testing.T) {
	ts := newPageServer(t, true) // seeds one INFO "hello ring" record

	get := func(path string) map[string]any {
		t.Helper()
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var data map[string]any
		if err := json.Unmarshal(mustReadAll(t, resp), &data); err != nil {
			t.Fatalf("response is not valid JSON: %v", err)
		}
		return data
	}

	// Default: enabled with entries.
	data := get("/logs")
	if data["enabled"] != true {
		t.Error("logs should be enabled")
	}

	// level=warn excludes the INFO record.
	data = get("/logs?level=warn")
	if data["enabled"] != true {
		t.Error("logs should be enabled")
	}
	entries, _ := data["entries"].([]any)
	if len(entries) != 0 {
		t.Errorf("level=warn filter returned %d entries, want 0", len(entries))
	}

	// level=info keeps the INFO record.
	data = get("/logs?level=info")
	entries, _ = data["entries"].([]any)
	if len(entries) != 1 {
		t.Errorf("level=info filter returned %d entries, want 1", len(entries))
	}

	// msg matching nothing flips to empty.
	data = get("/logs?msg=zzz-none")
	entries, _ = data["entries"].([]any)
	if len(entries) != 0 {
		t.Errorf("msg=zzz-none filter returned %d entries, want 0", len(entries))
	}
}

// The restricted page renders the access-denied error as JSON.
func TestRestrictedPageRenders(t *testing.T) {
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, nil, nil)
	rec := httptest.NewRecorder()
	d.RenderRestricted(rec, httptest.NewRequest(http.MethodGet, "/admin/config", nil), "blocked")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	var data map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["message"] != "blocked" {
		t.Errorf("message = %v, want 'blocked'", data["message"])
	}
}

// TestTracesPageWithLiveTrace pins the chat-trace field parsing in JSON.
func TestTracesPageWithLiveTrace(t *testing.T) {
	ring := logring.NewHandler(slog.NewTextHandler(io.Discard, nil), 100)
	slog.New(ring).Info("chat trace", "token", "1", "model", "m/a", "status", "ok", "ms", 42)
	slog.New(ring).Info("chat trace", "token", "2", "model", "m/b", "status", "error", "ms", 7, "error", "upstream")
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, slog.Default(), ring)
	ts := httptest.NewServer(d.APIHandler("traces"))
	t.Cleanup(ts.Close)
	resp, err := http.Get(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var data map[string]any
	if err := json.Unmarshal(mustReadAll(t, resp), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["enabled"] != true {
		t.Error("traces page should report enabled")
	}
	traces, _ := data["traces"].([]any)
	if len(traces) != 2 {
		t.Fatalf("traces count = %d, want 2", len(traces))
	}
}

// TestServeSPAFallsBackToIndex pins the SPA serving contract: a direct
// /admin/index.html request resolves the real file (no /admin double-nesting
// 404), and any other /admin/* path falls back to index.html.
func TestServeSPAFallsBackToIndex(t *testing.T) {
	d := &dashboard.Dashboard{}

	// /admin/index.html must serve the SPA HTML, not a FileServer 404 caused
	// by re-nesting the /admin prefix.
	rec := httptest.NewRecorder()
	d.ServeSPA(rec, httptest.NewRequest(http.MethodGet, "/admin/index.html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/index.html status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<html") && !strings.Contains(rec.Body.String(), "<!doctype html") {
		t.Errorf("GET /admin/index.html body is not SPA HTML: %.120q", rec.Body.String())
	}

	// /admin/overview has no dist file → index.html fallback.
	rec = httptest.NewRecorder()
	d.ServeSPA(rec, httptest.NewRequest(http.MethodGet, "/admin/overview", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/overview status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<html") && !strings.Contains(rec.Body.String(), "<!doctype html") {
		t.Errorf("GET /admin/overview body is not SPA HTML: %.120q", rec.Body.String())
	}
}

// TestServeSPACSPHeader pins the security header on every SPA response:
// both real dist assets and the index.html fallback must carry the CSP
// (frame-ancestors 'none' blocks clickjacking of the admin panel).
func TestServeSPACSPHeader(t *testing.T) {
	d := &dashboard.Dashboard{}

	for _, p := range []string{"/admin/index.html", "/admin/overview"} {
		rec := httptest.NewRecorder()
		d.ServeSPA(rec, httptest.NewRequest(http.MethodGet, p, nil))
		csp := rec.Header().Get("Content-Security-Policy")
		if csp == "" {
			t.Fatalf("GET %s: missing Content-Security-Policy header", p)
		}
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'", "script-src 'self'", "connect-src 'self'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("GET %s CSP %q missing %q", p, csp, want)
			}
		}
	}
}

// TestServeSPACacheControl pins the cache policy: index.html (direct and
// fallback) revalidates (no-cache), while Vite content-hashed files under
// assets/ are served as immutable (#312).
func TestServeSPACacheControl(t *testing.T) {
	d := &dashboard.Dashboard{}

	for _, p := range []string{"/admin/index.html", "/admin/overview"} {
		rec := httptest.NewRecorder()
		d.ServeSPA(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q, want no-cache", p, cc)
		}
	}

	assets, err := fs.Glob(dashboard.DistFS(), "assets/*.js")
	if err != nil || len(assets) == 0 {
		t.Fatalf("no hashed JS asset in embedded dist: %v (%d matches)", err, len(assets))
	}
	rec := httptest.NewRecorder()
	d.ServeSPA(rec, httptest.NewRequest(http.MethodGet, "/admin/"+assets[0], nil))
	cc := rec.Header().Get("Cache-Control")
	if !strings.Contains(cc, "immutable") || !strings.Contains(cc, "max-age=31536000") {
		t.Errorf("hashed asset Cache-Control = %q, want public, max-age=31536000, immutable", cc)
	}
}

// TestConfigPageExportWithoutEnvFile pins the export contract with no
// .env on disk (unified store): env_content still renders the live
// snapshot (not a template, not empty) and has_env_file reports false.
func TestConfigPageExportWithoutEnvFile(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, nil, nil)
	ts := httptest.NewServer(d.APIHandler("config"))
	t.Cleanup(ts.Close)
	resp, err := http.Get(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var data map[string]any
	if err := json.Unmarshal(mustReadAll(t, resp), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["has_env_file"] != false {
		t.Error("has_env_file should be false when no .env exists")
	}
	envContent, _ := data["env_content"].(string)
	if !strings.Contains(envContent, "# Live configuration export") {
		t.Errorf("env_content missing live-export header in:\n%s", envContent)
	}
	if !strings.Contains(envContent, "LOG_LEVEL=") {
		t.Errorf("env_content missing live keys in:\n%s", envContent)
	}
}

// TestConfigPageExportIgnoresFileBytes pins the unified-store read side
// (I4): env_content renders the mem snapshot even when the .env file says
// otherwise — file bytes never enter the request path. The export is LF
// (no CRLF passthrough: values come from parsed config, not file text).
func TestConfigPageExportIgnoresFileBytes(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	if err := os.WriteFile(".env", []byte("LOG_LEVEL=warn\r\nMODELS_ALLOW=models-file\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, nil, nil)
	ts := httptest.NewServer(d.APIHandler("config"))
	t.Cleanup(ts.Close)
	resp, err := http.Get(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var data map[string]any
	if err := json.Unmarshal(mustReadAll(t, resp), &data); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if data["has_env_file"] != true {
		t.Error("has_env_file should be true when a .env exists")
	}
	envContent, _ := data["env_content"].(string)
	if strings.Contains(envContent, "models-file") {
		t.Errorf("env_content leaked file bytes (want mem snapshot) in:\n%s", envContent)
	}
	if strings.Contains(envContent, "\r\n") {
		t.Errorf("env_content carries CRLF (want LF export) in:\n%s", envContent)
	}
	if !strings.Contains(envContent, "LOG_LEVEL=debug\n") {
		t.Errorf("env_content missing the live LOG_LEVEL line in:\n%s", envContent)
	}
}

// TestRenderConfigResultFragment pins the JSON result response: a config
// save result renders as a bare JSON object, not a full page.
func TestRenderConfigResultFragment(t *testing.T) {
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, nil, nil)

	fragReq := httptest.NewRequest(http.MethodPost, "/admin/config", nil)
	fragReq.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	d.RenderConfigResult(rec, fragReq, true, "Saved and reloaded")
	frag := rec.Body.String()
	if strings.Contains(frag, "<html") {
		t.Error("HX-Request config result rendered a full page")
	}
	for _, want := range []string{`"ok":true`, `"Saved and reloaded"`} {
		if !strings.Contains(frag, want) {
			t.Errorf("config fragment missing %q: %s", want, frag)
		}
	}

	plainReq := httptest.NewRequest(http.MethodPost, "/admin/config", nil)
	rec = httptest.NewRecorder()
	d.RenderConfigResult(rec, plainReq, false, "rejected")
	plain := rec.Body.String()
	if !strings.Contains(plain, `"ok":false`) || !strings.Contains(plain, "rejected") {
		t.Errorf("plain config result = %q, want JSON with ok:false and message", plain)
	}
}
