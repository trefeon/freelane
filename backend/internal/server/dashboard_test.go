package server_test

import (
	"encoding/json"
	"errors"
	"freelane/backend/internal/config"
	"freelane/backend/internal/dashboard"
	"freelane/backend/internal/testutil"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"
)

// dashboardServer returns an httptest server with AdminToken set (plus an
// optional config mutation hook), backed by one harness lane.
func dashboardServer(t *testing.T, adminToken string, mut func(*config.Config)) *httptest.Server {
	t.Helper()
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) {
		c.AdminToken = adminToken
		if mut != nil {
			mut(c)
		}
	}, testutil.NewLane())
	return ts
}

// noRedirectClient never follows redirects, so tests can assert on them.
func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func get(t *testing.T, url, cookie string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func postLogin(t *testing.T, url, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader("token="+token))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func bodyOf(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The cookie's Secure flag adapts to the connection protocol dynamically:
// on plain HTTP (common in self-hosted cloud VPS environments), Secure is false
// so browsers accept the cookie without silent drops; when behind an HTTPS
// reverse proxy (X-Forwarded-Proto: https) or direct TLS, Secure is true.
func TestDashboardCookieDynamicProtocol(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)

	// 1. Plain HTTP login -> Secure is false (works out-of-the-box on VPS).
	plain := postLogin(t, ts.URL+"/admin/login", "secret")
	defer func() { _ = plain.Body.Close() }()
	var admin *http.Cookie
	for _, cc := range plain.Cookies() {
		if cc.Name == "fl_admin" {
			admin = cc
			break
		}
	}
	if admin == nil {
		t.Fatal("plain-HTTP login did not set fl_admin")
		return
	}
	if admin.Secure {
		t.Error("plain-HTTP login must set Secure=false for zero-friction self-hosted VPS login")
	}
}

// The dashboard is open when ADMIN_TOKEN is unset (legacy behavior).
func TestDashboardOpenWithoutAdminToken(t *testing.T) {
	ts := dashboardServer(t, "", nil)
	resp := get(t, ts.URL+"/admin", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (open dashboard)", resp.StatusCode)
	}
	body := bodyOf(t, resp)
	if !strings.Contains(body, "freelane") && !strings.Contains(body, "admin") {
		t.Error("dashboard page missing SPA content")
	}
}

// Without a session cookie the dashboard redirects to the login page.
func TestDashboardRedirectsToLogin(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	resp := get(t, ts.URL+"/admin", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/login" {
		t.Fatalf("redirect location = %q, want /admin/login", loc)
	}
}

// Login flow: wrong token rejected, right token issues a cookie that unlocks
// the dashboard, and the cookie is HttpOnly + SameSite=Strict.
func TestDashboardLoginFlow(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)

	// Wrong token: 401 with JSON error, no cookie set.
	resp := postLogin(t, ts.URL+"/admin/login", "wrong")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong-token status = %d, want 401", resp.StatusCode)
	}
	body := bodyOf(t, resp)
	if !strings.Contains(body, "Invalid password") {
		t.Error("wrong-token response missing error message")
	}
	if c := resp.Cookies(); len(c) != 0 {
		t.Errorf("wrong token set cookies: %v", c)
	}

	// Correct token: redirect to /admin plus the session cookie.
	resp = postLogin(t, ts.URL+"/admin/login", "secret")
	// Drain and close the redirect body (it has none) so the connection is
	// released back to the client pool instead of leaking per run.
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin" {
		t.Fatalf("login redirect = %q, want /admin", loc)
	}
	// The login response carries the session cookie plus the double-submit
	// CSRF cookie (fl_csrf, readable by the SPA); the session cookie is the
	// one that must be HttpOnly + SameSite=Strict.
	var c *http.Cookie
	for _, cc := range resp.Cookies() {
		if cc.Name == "fl_admin" {
			c = cc
			break
		}
	}
	if c == nil || c.Value == "" {
		t.Fatal("login did not set the fl_admin session cookie")
		return
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie flags wrong: HttpOnly=%v SameSite=%v", c.HttpOnly, c.SameSite)
	}

	// The cookie unlocks /admin.
	authed := get(t, ts.URL+"/admin", c.Name+"="+c.Value)
	defer func() { _ = authed.Body.Close() }()
	if authed.StatusCode != http.StatusOK {
		t.Fatalf("authed status = %d, want 200", authed.StatusCode)
	}
	if !strings.Contains(bodyOf(t, authed), "freelane") {
		t.Error("authed dashboard missing SPA content")
	}
}

// Tampered cookies are rejected (HMAC validation).
func TestDashboardRejectsTamperedCookie(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	// A syntactically valid-looking but unsigned cookie value.
	resp := get(t, ts.URL+"/admin", "fl_admin=9999999999.deadbeef")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("tampered-cookie status = %d, want 302 redirect to login", resp.StatusCode)
	}
}

// lockoutBound matches server.maxLoginFails (5), pinned by
// TestAdminAuthLockoutBound in auth_internal_test.go; this test drives the
// HTTP surface with one more attempt than the bound.
const lockoutBound = 5

// Assets are public (the login page loads them without a cookie).
func TestDashboardAssetsPublic(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	distFS := dashboard.DistFS()
	entries, err := fs.ReadDir(distFS, "assets")
	if err != nil || len(entries) == 0 {
		t.Fatalf("no assets in dist: %v", err)
	}
	assetPath := "/admin/assets/" + entries[0].Name()
	resp := get(t, ts.URL+assetPath, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("asset status = %d, want 200 without a cookie (path: %s)", resp.StatusCode, assetPath)
	}
}

// With ADMIN_TOKEN unset (optional auth), the secret-bearing admin routes
// are loopback-only (SEC-2): a remote client gets 403, not 200, even when
// its Host header is loopback-named.
func TestDashboardConfigRemoteForbiddenWhenUnset(t *testing.T) {
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "" }, testutil.NewLane())
	req := httptest.NewRequest(http.MethodGet, "/admin/config", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	req.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote config status = %d, want 403 (loopback-only when ADMIN_TOKEN unset)", rec.Code)
	}
}

// TestDashboardConfigLoopbackAllowedWhenUnset: a genuine loopback client can
// read the config page and API and save a new .env when ADMIN_TOKEN is unset.
func TestDashboardConfigLoopbackAllowedWhenUnset(t *testing.T) {
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "" }, testutil.NewLane())

	// The SPA config editor page.
	page := httptest.NewRequest(http.MethodGet, "/admin/config", nil)
	page.RemoteAddr = "127.0.0.1:1234"
	page.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, page)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback config page status = %d, want 200", rec.Code)
	}

	// The JSON config API.
	api := httptest.NewRequest(http.MethodGet, "/admin/api/config", nil)
	api.RemoteAddr = "127.0.0.1:1234"
	api.Host = "127.0.0.1:3457"
	rec = httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, api)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback config API status = %d, want 200", rec.Code)
	}

	// A save from a loopback client succeeds (temp dir: never touch a repo
	// .env). No process env override (TestMain strips ambient config env).
	t.Chdir(testutil.TempDir(t))
	body := "SAFE_MODE=false\nTRANSIENT_RETRIES=3\n"
	save := httptest.NewRequest(http.MethodPost, "/admin/config", strings.NewReader(body))
	save.Header.Set("Content-Type", "text/plain")
	save.RemoteAddr = "127.0.0.1:1234"
	save.Host = "127.0.0.1:3457"
	rec = httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, save)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback config save status = %d: %s", rec.Code, rec.Body.String())
	}
	if respBody := rec.Body.String(); !strings.Contains(respBody, `"ok":true`) {
		t.Errorf("loopback config save body = %q, want ok:true", respBody)
	}
}

// TestDashboardConfigDNSRebindForbidden: a DNS-rebinding page resolves an
// attacker domain to 127.0.0.1, so it arrives with a loopback RemoteAddr —
// the loopback-named Host check must still reject it (SEC-2).
func TestDashboardConfigDNSRebindForbidden(t *testing.T) {
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "" }, testutil.NewLane())
	req := httptest.NewRequest(http.MethodGet, "/admin/config", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Host = "evil.example"
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DNS-rebinding config status = %d, want 403 (loopback addr + attacker Host)", rec.Code)
	}
}

// TestDashboardConfigIPv6LoopbackAllowed: the IPv6 loopback form
// ([::1]:port) passes the gate on both RemoteAddr and Host.
func TestDashboardConfigIPv6LoopbackAllowed(t *testing.T) {
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "" }, testutil.NewLane())
	req := httptest.NewRequest(http.MethodGet, "/admin/config", nil)
	req.RemoteAddr = "[::1]:1234"
	req.Host = "[::1]:3457"
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("IPv6 loopback config status = %d, want 200", rec.Code)
	}
}

// TestDashboardLogsRemoteForbiddenWhenUnset: the logs API carries the same
// loopback-only gate as config when ADMIN_TOKEN is unset.
func TestDashboardLogsRemoteForbiddenWhenUnset(t *testing.T) {
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "" }, testutil.NewLane())
	req := httptest.NewRequest(http.MethodGet, "/admin/api/logs", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	req.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote logs status = %d, want 403", rec.Code)
	}
}

// TestDashboardConfigSaveEnvOverrideReported pins the fail-loud behavior: a
// save whose keys are shadowed by real process environment variables
// (precedence env > .env > JSON) still persists the file but reports
// ok:false with the overridden key names instead of a green all-clear.
func TestDashboardConfigSaveEnvOverrideReported(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	t.Setenv("API_KEYS", "env-key")
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "" }, testutil.NewLane())

	body := "API_KEYS=file-key\nSAFE_MODE=false\n"
	req := httptest.NewRequest(http.MethodPost, "/admin/config", strings.NewReader(body))
	req.Header.Set("Content-Type", "text/plain")
	req.RemoteAddr = "127.0.0.1:1234" // loopback client: the open-mode gate
	req.Host = "127.0.0.1:3457"
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("config save status = %d, want 200 (write succeeded): %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.OK {
		t.Fatalf("save reported ok:true, want ok:false (API_KEYS env override): %q", out.Message)
	}
	if !strings.Contains(out.Message, "API_KEYS") {
		t.Errorf("override message = %q, want it to list API_KEYS", out.Message)
	}
	if strings.Contains(out.Message, "SAFE_MODE") {
		t.Errorf("override message = %q, must not list SAFE_MODE (no env var set for it)", out.Message)
	}
	// The file is still persisted — env outranks .env, so no rollback.
	env, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(env) != body {
		t.Errorf(".env after override save = %q, want %q (persisted, not rolled back)", env, body)
	}
}

// TestDashboardLogoutClearsCookie: POST /admin/logout clears the fl_admin
// cookie (MaxAge<0) and answers JSON ok:true; a session-less client is then
// back behind the cookie gate. GET /admin/logout is unregistered (SPA
// fallthrough, clears nothing): the SPA logs out via POST
// (Sidebar.svelte handleLogout). Logout must work without a valid cookie
// (expired sessions).
func TestDashboardLogoutClearsCookie(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	// GET /admin/logout is unregistered: it falls through to the SPA shell
	// like any other unknown /admin/* path — and, crucially, clears no
	// cookie (the logout handler is POST-only now).
	getResp := get(t, ts.URL+"/admin/logout", cookie)
	func() { _ = getResp.Body.Close() }()
	unknownResp := get(t, ts.URL+"/admin/definitely-not-a-route", cookie)
	func() { _ = unknownResp.Body.Close() }()
	if getResp.StatusCode != unknownResp.StatusCode {
		t.Fatalf("logout GET status = %d, want the SPA-fallthrough status %d", getResp.StatusCode, unknownResp.StatusCode)
	}
	for _, c := range getResp.Cookies() {
		if c.Name == "fl_admin" && c.MaxAge < 0 {
			t.Fatal("logout GET cleared the fl_admin cookie (GET must not log out)")
		}
	}

	// POST logout clears the cookie and answers JSON ok:true.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/admin/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout POST status = %d, want 200", resp.StatusCode)
	}
	if b := bodyOf(t, resp); !strings.Contains(b, `"ok":true`) {
		t.Errorf("logout POST body = %q, want ok:true JSON", b)
	}
	cleared := false
	for _, c := range resp.Cookies() {
		if c.Name == "fl_admin" {
			cleared = true
			if c.MaxAge >= 0 {
				t.Errorf("logout cookie MaxAge = %d, want < 0 (expired)", c.MaxAge)
			}
		}
	}
	if !cleared {
		t.Fatal("logout response did not set an expiring fl_admin cookie")
	}

	// Without the cookie the sensitive API is behind the gate again.
	gateReq := httptest.NewRequest(http.MethodGet, "/admin/api/config", nil)
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, gateReq)
	if rec.Code != http.StatusFound {
		t.Fatalf("config after logout status = %d, want 302 login redirect", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin/login" {
		t.Errorf("config-after-logout Location = %q, want /admin/login", loc)
	}

	// POST logout without a cookie (expired session) still answers ok:true.
	req2, err := http.NewRequest(http.MethodPost, ts.URL+"/admin/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := noRedirectClient().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("logout POST status = %d, want 200", resp2.StatusCode)
	}
	if b := bodyOf(t, resp2); !strings.Contains(b, `"ok":true`) {
		t.Errorf("logout POST body = %q, want ok:true JSON", b)
	}
}

func TestDashboardLoginRateLimit(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	for range lockoutBound + 1 {
		resp := postLogin(t, ts.URL+"/admin/login", "wrong")
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	resp := postLogin(t, ts.URL+"/admin/login", "secret")
	defer func() { _ = resp.Body.Close() }()
	if !strings.Contains(bodyOf(t, resp), "Too many failed attempts") {
		t.Error("rate-limited login did not show lockout message")
	}
}

// --- config editor ---

// postConfig submits .env content to the authed config endpoint.
func postConfig(t *testing.T, url, cookie, content string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/admin/config", strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Cookie", cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// authedCookie logs into the test dashboard and returns the fl_admin
// session cookie (the login response also carries the non-HttpOnly
// double-submit CSRF cookie, so the session cookie is matched by name).
func authedCookie(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	resp := postLogin(t, ts.URL+"/admin/login", "secret")
	defer func() { _ = resp.Body.Close() }()
	for _, c := range resp.Cookies() {
		if c.Name == "fl_admin" {
			return c.Name + "=" + c.Value
		}
	}
	t.Fatal("login did not set the fl_admin session cookie")
	return ""
}

func postJSON(t *testing.T, url, cookie, path, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// A valid .env save persists the file and reports success.
func TestDashboardConfigSave(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	// Seed a prior .env with an unrelated key to prove the editor replaces
	// the file wholesale (not merge).
	if err := os.WriteFile(".env", []byte("SAFE_MODE=false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	content := "# my config\nTRANSIENT_RETRIES=3\nSAFE_MODE=true\n"
	resp := postConfig(t, ts.URL, cookie, content)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(bodyOf(t, resp), "Saved and reloaded") {
		t.Error("save response missing success class")
	}
	got, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf(".env after save = %q, want %q", got, content)
	}
}

// A rejected save restores the previous .env content (rollback).
func TestDashboardConfigSaveRejectedRollsBack(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	original := "SAFE_MODE=true\n"
	if err := os.WriteFile(".env", []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	// LISTEN_ADDR without a port fails Validate — the save must be rejected
	// and the file restored.
	resp := postConfig(t, ts.URL, cookie, "LISTEN_ADDR=127.0.0.1\n")
	defer func() { _ = resp.Body.Close() }()
	if !strings.Contains(bodyOf(t, resp), "Configuration rejected") {
		t.Error("rejected save missing error class")
	}
	got, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf(".env after rejected save = %q, want original %q", got, original)
	}
}

// TestDashboardConfigSaveRejectedUnreadableEnv pins the rollback guard for a
// present-but-unreadable .env: os.ReadFile fails for reasons other than
// absence (permissions, ACL), so the rollback must NOT remove the file —
// deleting it would destroy the operator's .env even though writeFileAtomic
// (temp + rename) could overwrite it. The rejected save leaves the newly
// written content in place and reports the rejection. POSIX-only: chmod 000
// does not block reads on Windows.
func TestDashboardConfigSaveRejectedUnreadableEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 000 does not make a file unreadable on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission bits")
	}
	t.Chdir(testutil.TempDir(t))
	// Present-but-unreadable: a file ReadFile cannot open, while the
	// rename-over in writeFileAtomic still succeeds (only the directory needs
	// write permission).
	if err := os.WriteFile(".env", []byte("SAFE_MODE=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(".env", 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(".env"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup: ReadFile = %v, want a non-NotExist error", err)
		return
	}
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	// LISTEN_ADDR without a port fails Validate — the save is rejected after
	// the .env was overwritten; the rollback must leave the file in place.
	resp := postConfig(t, ts.URL, cookie, "LISTEN_ADDR=127.0.0.1\n")
	defer func() { _ = resp.Body.Close() }()
	if !strings.Contains(bodyOf(t, resp), "Configuration rejected") {
		t.Error("rejected save missing error class")
	}
	if _, statErr := os.Stat(".env"); statErr != nil {
		t.Errorf(".env deleted by the rollback of an unreadable original: %v", statErr)
	}
}

// The config page renders the effective values with secrets redacted.
func TestDashboardConfigPage(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/admin/api/config", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("config api status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"has_env_file"`, `"effective"`, `"LISTEN_ADDR"`, `"API_KEYS"`, `"env_content"`} {
		if !strings.Contains(body, want) {
			t.Errorf("config api missing %q in: %s", want, body)
		}
	}
}

// postForm submits a urlencoded form to an admin POST endpoint (the browser
// dashboard's native wire format).
func postForm(t *testing.T, url, cookie, path string, form url.Values) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// A browser urlencoded save must decode the textarea's "content" field; a
// raw urlencoded body written verbatim as .env would destroy the file
// ("content=KEY=VALUE..."). The reload must also succeed on the decoded
// values.
func TestDashboardConfigSaveURLEncoded(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	content := "# my config\nTRANSIENT_RETRIES=3\nSAFE_MODE=true\n"
	resp := postForm(t, ts.URL, cookie, "/admin/config", url.Values{"content": {content}})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(bodyOf(t, resp), "Saved and reloaded") {
		t.Error("urlencoded save response missing success class")
	}
	got, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf(".env after urlencoded save = %q, want decoded %q (not \"content=...\")", got, content)
	}
}

// Cross-origin admin POSTs must be rejected (CSRF): a browser on another
// origin sends Origin (and/or Sec-Fetch-Site) on every request, while curl
// and API clients send neither. Matching Origin and no-header requests pass.
// /admin/logout is the state-changing POST target (the token routes died
// with the pooled transport): it answers JSON ok:true on the pass paths.
func TestDashboardCSRF(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	// Cross-origin Origin → 403 with the rejection fragment.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/admin/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", "http://evil.example")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin POST status = %d, want 403", resp.StatusCode)
	}
	if !strings.Contains(body, "Cross-origin request rejected.") {
		t.Errorf("cross-origin body = %q, want rejection message", body)
	}

	// Cross-site Sec-Fetch-Site (no Origin) → 403.
	req, err = http.NewRequest(http.MethodPost, ts.URL+"/admin/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err = noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site Sec-Fetch-Site POST status = %d, want 403", resp.StatusCode)
	}

	// Matching Origin (the proxy's own authority) → passes.
	req, err = http.NewRequest(http.MethodPost, ts.URL+"/admin/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", ts.URL)
	resp, err = noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := bodyOf(t, resp); !strings.Contains(body, `"ok":true`) && !strings.Contains(body, `"ok": true`) {
		t.Errorf("same-origin POST body = %q, want ok:true (matching Origin must pass)", body)
	}

	// No Origin/Sec-Fetch-Site headers (curl, API clients) → passes.
	resp = postJSON(t, ts.URL, cookie, "/admin/logout", "")
	if body := bodyOf(t, resp); !strings.Contains(body, `"ok":true`) && !strings.Contains(body, `"ok": true`) {
		t.Errorf("no-header POST body = %q, want ok:true (header-less clients must pass)", body)
	}
}
