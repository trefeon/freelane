package server_test

// Dashboard HTTP edge tests for config-save guards (incl. the
// empty-content regression), reload failure, CSRF combos, cookie edges,
// assets, and login-without-token.
// Split from dashboard_test.go because that file is already ~1000 lines.

import (
	"encoding/json"
	"freelane/backend/internal/config"
	"freelane/backend/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
)

// TestDashboardConfigSaveEmptyContentRejected pins the empty-content guard:
func TestDashboardConfigSaveEmptyContentRejected(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	original := "SAFE_MODE=true\nTRANSIENT_RETRIES=3\n"
	if err := os.WriteFile(".env", []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	// urlencoded POST with no content= field at all.
	resp := postForm(t, ts.URL, cookie, "/admin/config", url.Values{})
	body := bodyOf(t, resp)
	if !strings.Contains(body, "empty .env content") {
		t.Errorf("no-content-field response = %q, want empty-content rejection", body)
	}

	// Empty text/plain body.
	resp = postConfig(t, ts.URL, cookie, "")
	if body := bodyOf(t, resp); !strings.Contains(body, "empty .env content") {
		t.Errorf("empty-body response = %q, want empty-content rejection", body)
	}

	// Whitespace-only body.
	resp = postConfig(t, ts.URL, cookie, "   \n\t")
	if body := bodyOf(t, resp); !strings.Contains(body, "empty .env content") {
		t.Errorf("whitespace-body response = %q, want empty-content rejection", body)
	}

	got, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf(".env after empty saves = %q, want untouched %q", got, original)
	}
}

// TestDashboardConfigSaveOversizedBody pins the 64KB editor cap: a larger
// payload is rejected before any write and the file is preserved.
func TestDashboardConfigSaveOversizedBody(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	original := "SAFE_MODE=true\n"
	if err := os.WriteFile(".env", []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	resp := postConfig(t, ts.URL, cookie, strings.Repeat("a", 64<<10+1))
	body := bodyOf(t, resp)
	if !strings.Contains(body, "Failed to read request body") {
		t.Errorf("oversized save response = %q, want read failure", body)
	}
	got, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf(".env after oversized save = %q, want untouched %q", got, original)
	}
}

// TestDashboardConfigSaveConcurrent pins last-writer-wins under concurrency:
// two simultaneous saves serialize on adminSaveMu and the final .env is
// exactly one of the two contents — never a torn merge.
func TestDashboardConfigSaveConcurrent(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	contentA := "# config A\nSAFE_MODE=true\nTRANSIENT_RETRIES=3\n"
	contentB := "# config B\nSAFE_MODE=false\nLISTEN_ADDR=127.0.0.1:9999\n"

	var wg sync.WaitGroup
	responses := make([]string, 2)
	for i, content := range []string{contentA, contentB} {
		wg.Add(1)
		go func(i int, content string) {
			defer wg.Done()
			resp := postConfig(t, ts.URL, cookie, content)
			responses[i] = bodyOf(t, resp)
		}(i, content)
	}
	wg.Wait()

	for i, body := range responses {
		if !strings.Contains(body, "Saved and reloaded") {
			t.Errorf("concurrent save %d response = %q, want success", i, body)
		}
	}
	env, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	got := string(env)
	if got != contentA && got != contentB {
		t.Errorf(".env after concurrent saves = %q, want exactly contentA or contentB", got)
	}
}

// TestDashboardConfigSaveWhenEnvAbsent: a valid save with no prior .env
// creates the file.
func TestDashboardConfigSaveWhenEnvAbsent(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	content := "# fresh\nSAFE_MODE=true\n"
	resp := postConfig(t, ts.URL, cookie, content)
	if body := bodyOf(t, resp); !strings.Contains(body, "Saved and reloaded") {
		t.Fatalf("save response = %q, want success", body)
	}
	got, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf(".env = %q, want %q", got, content)
	}
}

// TestDashboardConfigSaveRejectedRemovesFile: a rejected save with no prior
// .env removes the file it wrote (nothing to restore) instead of leaving a
// broken .env behind.
func TestDashboardConfigSaveRejectedRemovesFile(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	// LISTEN_ADDR without a port fails Validate.
	resp := postConfig(t, ts.URL, cookie, "LISTEN_ADDR=127.0.0.1\n")
	if body := bodyOf(t, resp); !strings.Contains(body, "Configuration rejected") {
		t.Fatalf("save response = %q, want rejection", body)
	}
	if _, err := os.Stat(".env"); !os.IsNotExist(err) {
		t.Errorf(".env still exists after rejected save with no prior file (err=%v)", err)
	}
}

// TestDashboardReloadFailureKeepsConfig pins handleReload's failure path: an
// invalid .env yields 500 reload_failed and the live config stays in force.
func TestDashboardReloadFailureKeepsConfig(t *testing.T) {
	t.Chdir(testutil.TempDir(t))
	if err := os.WriteFile(".env", []byte("LISTEN_ADDR=127.0.0.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) { c.AdminToken = "secret" }, testutil.NewLane())

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/admin/reload", nil, map[string]string{"Authorization": "Bearer secret"})
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("reload status = %d, want 500: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "reload_failed") {
		t.Errorf("reload body missing reload_failed: %s", data)
	}

	// The old config is still live: the server keeps serving the lane
	// catalog it booted with (the failed reload never swapped it out).
	resp, data = doJSON(t, http.MethodGet, ts.URL+"/healthz", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d: %s", resp.StatusCode, data)
	}
	var hz struct {
		Status string `json:"status"`
		Lanes  int    `json:"lanes"`
	}
	if err := json.Unmarshal(data, &hz); err != nil {
		t.Fatal(err)
	}
	if hz.Status != "ok" || hz.Lanes != 1 {
		t.Errorf("healthz after failed reload = status %q lanes %d, want ok 1 (cfg unchanged)", hz.Status, hz.Lanes)
	}
}

// --- CSRF ---

// csrfPost issues a POST with the given extra headers and returns the body.
// The CSRF probes target /admin/logout: the surviving state-changing admin
// POST (no auth level of its own, so a non-403 status proves the gate let it
// through to the handler).
func csrfPost(t *testing.T, url, cookie, path, body string, hdr map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, bodyOf(t, resp)
}

// TestDashboardCSRFOriginNull: a sandboxed iframe's "Origin: null" must be
// rejected — it parses to an empty host that cannot match the proxy's own.
func TestDashboardCSRFOriginNull(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)
	status, body := csrfPost(t, ts.URL, cookie, "/admin/logout", "", map[string]string{"Origin": "null"})
	if status != http.StatusForbidden {
		t.Fatalf("Origin:null POST status = %d, want 403", status)
	}
	if !strings.Contains(body, "Cross-origin request rejected.") {
		t.Errorf("Origin:null body = %q, want rejection message", body)
	}
}

// TestDashboardCSRFDifferentPortOrigin: an Origin whose port differs from the
// listener's is a different origin and must be rejected (host comparison
// includes the port).
func TestDashboardCSRFDifferentPortOrigin(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)
	status, body := csrfPost(t, ts.URL, cookie, "/admin/logout", "", map[string]string{"Origin": "http://127.0.0.1:1"})
	if status != http.StatusForbidden {
		t.Fatalf("different-port Origin POST status = %d, want 403", status)
	}
	if !strings.Contains(body, "Cross-origin request rejected.") {
		t.Errorf("different-port body = %q, want rejection message", body)
	}
}

// TestDashboardCSRFSecFetchSiteCombos drives the Sec-Fetch-Site matrix: a
// cross-site fetch marker rejects even with a matching Origin, a cross-site
// Origin rejects even with same-origin Sec-Fetch-Site, and same-origin /
// none pass through.
func TestDashboardCSRFSecFetchSiteCombos(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)
	host := strings.TrimPrefix(ts.URL, "http://")

	cases := []struct {
		name string
		hdr  map[string]string
		want int
	}{
		{"matching origin + cross-site fetch", map[string]string{"Origin": ts.URL, "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"cross-site origin + same-origin fetch", map[string]string{"Origin": "http://evil.example", "Sec-Fetch-Site": "same-origin"}, http.StatusForbidden},
		{"matching origin + same-origin fetch", map[string]string{"Origin": ts.URL, "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"matching origin + none fetch", map[string]string{"Origin": ts.URL, "Sec-Fetch-Site": "none"}, http.StatusOK},
		{"no origin + same-origin fetch", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := csrfPost(t, ts.URL, cookie, "/admin/logout", "", tc.hdr)
			if status != tc.want {
				t.Errorf("status = %d, want %d (body %q, host %q)", status, tc.want, body, host)
			}
		})
	}
}

// TestDashboardCSRFLoginGate: the login POST consumes the per-IP attempt
// budget, so it must carry the same CSRF gate as the other mutating admin
// routes — a cross-origin POST is rejected before it can burn a victim's
// login attempts (repeatable cross-site lockout DoS). Header-less clients
// (curl, API clients, tests) still pass through and can log in.
func TestDashboardCSRFLoginGate(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)

	status, body := csrfPost(t, ts.URL, "", "/admin/login", "token=secret", map[string]string{"Origin": "http://evil.example"})
	if status != http.StatusForbidden {
		t.Fatalf("cross-origin login POST status = %d, want 403", status)
	}
	if !strings.Contains(body, "Cross-origin request rejected.") {
		t.Errorf("cross-origin login body = %q, want rejection message", body)
	}

	// Header-less POST (curl/legacy clients) must still authenticate.
	resp := postLogin(t, ts.URL+"/admin/login", "secret")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("header-less login POST status = %d, want 302", resp.StatusCode)
	}
	// The login response carries the fl_admin session cookie AND the
	// non-HttpOnly fl_csrf double-submit cookie (the SPA echoes it as
	// X-CSRF-Token), so the assertion matches by name.
	cookies := resp.Cookies()
	if len(cookies) != 2 {
		t.Errorf("header-less login cookies = %d, want 2 (fl_admin + fl_csrf)", len(cookies))
	}
	foundAdmin, foundCSRF := false, false
	for _, c := range cookies {
		switch c.Name {
		case "fl_admin":
			foundAdmin = true
		case "fl_csrf":
			foundCSRF = true
		}
	}
	if !foundAdmin || !foundCSRF {
		t.Errorf("login cookies = %v, want fl_admin and fl_csrf", cookies)
	}
}

// --- cookie / auth edges ---

// TestDashboardMalformedCookieRedirects: a cookie value without the expiry
// dot separator fails validation → 302 to login.
func TestDashboardMalformedCookieRedirects(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	resp := get(t, ts.URL+"/admin", "fl_admin=no-dot-here")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("malformed-cookie status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/login" {
		t.Errorf("redirect location = %q, want /admin/login", loc)
	}
}

// TestDashboardSensitiveRemoteWithCookieAllowed: with ADMIN_TOKEN set the
// cookie IS the gate — a remote client holding a valid session cookie may
// read the sensitive config page (the loopback restriction only applies in
// the default-open mode).
func TestDashboardSensitiveRemoteWithCookieAllowed(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	cookie := authedCookie(t, ts)

	req := httptest.NewRequest(http.MethodGet, "/admin/config", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	req.Header.Set("Cookie", cookie)
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("remote authed config status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestDashboardAssetsNoListing404 pins the asset gate: directory requests
// never render a listing, and unknown assets 404.
func TestDashboardAssetsNoListing404(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)

	resp := get(t, ts.URL+"/admin/assets/", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /admin/assets/ status = %d, want 404 (no listing)", resp.StatusCode)
	}

	resp = get(t, ts.URL+"/admin/assets/nope.css", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown asset status = %d, want 404", resp.StatusCode)
	}
}

// TestDashboardLoginGETWhenUnset: with ADMIN_TOKEN unset, GET /admin/login
// redirects straight to the dashboard (no login page exists).
func TestDashboardLoginGETWhenUnset(t *testing.T) {
	ts := dashboardServer(t, "", nil)
	resp := get(t, ts.URL+"/admin/login", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login GET status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin" {
		t.Errorf("redirect location = %q, want /admin", loc)
	}
}

// TestDashboardLoginGETWithToken serves the SPA login page (HTML), not a JSON
// error body: the Svelte form must be reachable without a session cookie.
func TestDashboardLoginGETWithToken(t *testing.T) {
	ts := dashboardServer(t, "secret", nil)
	resp := get(t, ts.URL+"/admin/login", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login GET status = %d, want 200", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "text/html") {
		t.Errorf("login GET Content-Type = %q, want text/html (SPA page)", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "<div id=\"app\">") {
		t.Errorf("login GET body does not look like the SPA index (missing #app mount)")
	}
}
