package admin

import (
	"fmt"
	"freebuff-proxy/backend/internal/config"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Internal auth tests: these exercise AdminAuth with the real constants, so
// the lockout bound and map cap cannot drift from the public behavior the
// dashboard rate-limit test depends on. Moved with the admin surface out of
// package server (gateway purge); the Server-coupled reqID/error tests stay
// behind in package server.

func TestAdminAuthLockoutBound(t *testing.T) {
	a := newAdminAuth()
	// maxLoginFails wrong attempts fill the counter; the next allow() must
	// deny while the lockout window is active.
	for range maxLoginFails {
		a.recordFail("10.0.0.1")
	}
	if a.allow("10.0.0.1") {
		t.Fatal("allow() = true after maxLoginFails failures, want locked out")
	}
	// A successful login from the same IP clears the lockout.
	a.clearFails("10.0.0.1")
	if !a.allow("10.0.0.1") {
		t.Fatal("allow() = false after clearFails, want allowed")
	}
}

func TestAdminAuthExpiredLockoutEvicts(t *testing.T) {
	a := newAdminAuth()
	a.fails["10.0.0.9"] = failEntry{count: 0, until: time.Now().Add(-time.Second)}
	if !a.allow("10.0.0.9") {
		t.Fatal("allow() = false after lockout expiry, want allowed")
	}
	if _, ok := a.fails["10.0.0.9"]; ok {
		t.Fatal("expired fail entry not evicted")
	}
}

func TestAdminAuthFailsMapCapped(t *testing.T) {
	a := newAdminAuth()
	// More distinct fresh-lockout IPs than the cap: the map must stay
	// bounded even though no entry has expired.
	for i := range loginFailsCap + 100 {
		ip := fmt.Sprintf("10.%d.%d.%d", (i>>16)&0xff, (i>>8)&0xff, i&0xff)
		a.recordFail(ip)
	}
	if got := len(a.fails); got > loginFailsCap {
		t.Fatalf("fails map = %d entries, want <= %d", got, loginFailsCap)
	}
}

func TestAdminCookieDynamicProtocol(t *testing.T) {
	a := newAdminAuth()
	reqHTTP := httptest.NewRequest(http.MethodGet, "http://192.168.1.100:3457/admin", nil)
	reqHTTPS := httptest.NewRequest(http.MethodGet, "http://192.168.1.100:3457/admin", nil)
	reqHTTPS.Header.Set("X-Forwarded-Proto", "https")

	// 1. Plain HTTP -> Secure is false (zero friction for self-hosted cloud VPS users).
	rec1 := httptest.NewRecorder()
	a.setCookie(rec1, reqHTTP)
	if rec1.Result().Cookies()[0].Secure {
		t.Error("plain-HTTP cookie must have Secure: false by default")
	}
	if csrfCookie("csrf1", reqHTTP).Secure {
		t.Error("plain-HTTP csrfCookie must have Secure: false by default")
	}

	// 2. HTTPS (via X-Forwarded-Proto or TLS) -> Secure is true.
	rec2 := httptest.NewRecorder()
	a.setCookie(rec2, reqHTTPS)
	if !rec2.Result().Cookies()[0].Secure {
		t.Error("HTTPS cookie must have Secure: true")
	}
	if !csrfCookie("csrf2", reqHTTPS).Secure {
		t.Error("HTTPS csrfCookie must have Secure: true")
	}

	// 3. Explicit force via ADMIN_FORCE_SECURE_COOKIES=true -> Secure is true even on plain HTTP.
	t.Setenv("ADMIN_FORCE_SECURE_COOKIES", "true")
	rec3 := httptest.NewRecorder()
	a.setCookie(rec3, reqHTTP)
	if !rec3.Result().Cookies()[0].Secure {
		t.Error("ADMIN_FORCE_SECURE_COOKIES=true must enforce Secure: true even on plain HTTP")
	}
}

// TestAdminCookieExpiredRedirects pins the expired-but-valid-HMAC cookie
// path: a correctly signed cookie whose expiry is in the past must fail
// validation and redirect to login, while the same signing with a future
// expiry is accepted — proving the expiry check, not the HMAC, is the gate.
func TestAdminCookieExpiredRedirects(t *testing.T) {
	auth := newAdminAuth()
	cfg := &config.Config{AdminToken: "secret"}
	a := &adminHandlers{
		adminAuth: auth,
		cfgLoad:   func() *config.Config { return cfg },
		logfunc:   func() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) },
	}
	h := a.dashboardAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	expired := auth.cookieValue(time.Now().Add(-time.Hour))
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(&http.Cookie{Name: AdminCookieName, Value: expired})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expired-valid cookie status = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin/login" {
		t.Errorf("redirect location = %q, want /admin/login", loc)
	}

	// Same signature machinery, future expiry → accepted.
	future := auth.cookieValue(time.Now().Add(time.Hour))
	req2 := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req2.AddCookie(&http.Cookie{Name: AdminCookieName, Value: future})
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Errorf("future-valid cookie status = %d, want 200 (HMAC + expiry both valid)", rec2.Code)
	}
}

func testIP(n int) string {
	// Distinct, fresh per-IP hosts for the global-budget tests.
	return "10." + string(rune('0'+n/1000%10)) + "." + string(rune('0'+n/100%10)) + "." + string(rune('0'+n%100/10)) + string(rune('0'+n%10))
}

// TestAdminAuthGlobalBudget pins the process-wide failed-login budget
// : failures from DISTINCT source IPs never trip the per-IP lockout,
// but crossing loginGlobalFailMax inside one window locks every source, and
// each subsequent breach escalates the lockout by doubling up to the cap.
func TestAdminAuthGlobalBudget(t *testing.T) {
	a := newAdminAuth()
	for i := range loginGlobalFailMax {
		a.recordFail(testIP(i))
	}
	if a.allow(testIP(9999)) {
		t.Fatal("allow() = true after the process-wide budget was crossed, want global lockout")
	}
	if a.globalLevel != 1 {
		t.Errorf("globalLevel = %d, want 1 after first breach", a.globalLevel)
	}
	if until := time.Until(a.globalUntil); until < loginGlobalLockout-time.Second || until > loginGlobalLockout+time.Second {
		t.Errorf("first global lockout = %v, want ~%v", until, loginGlobalLockout)
	}

	// While the global lockout is active the budget is not re-armed.
	for i := range loginGlobalFailMax {
		a.recordFail(testIP(10000 + i))
	}
	if a.globalLevel != 1 {
		t.Errorf("globalLevel = %d during active lockout, want still 1", a.globalLevel)
	}

	// After expiry, a fresh breach doubles the lockout.
	a.globalUntil = time.Now().Add(-time.Second)
	a.globalWindow = time.Now().Add(-2 * loginGlobalWindow)
	a.globalFails = 0
	for i := range loginGlobalFailMax {
		a.recordFail(testIP(20000 + i))
	}
	if a.globalLevel != 2 {
		t.Errorf("globalLevel = %d after second breach, want 2", a.globalLevel)
	}
	if until := time.Until(a.globalUntil); until < 2*loginGlobalLockout-time.Second || until > 2*loginGlobalLockout+time.Second {
		t.Errorf("second global lockout = %v, want ~%v (doubled)", until, 2*loginGlobalLockout)
	}

	// The lockout duration is capped at loginGlobalLockoutMax.
	a.globalUntil = time.Now().Add(-time.Second)
	a.globalWindow = time.Now().Add(-2 * loginGlobalWindow)
	a.globalFails = 0
	for i := range 10 {
		a.globalUntil = time.Now().Add(-time.Second)
		a.globalWindow = time.Now().Add(-2 * loginGlobalWindow)
		a.globalFails = 0
		for range loginGlobalFailMax {
			a.recordFail(testIP(30000 + i))
		}
	}
	if until := time.Until(a.globalUntil); until > loginGlobalLockoutMax {
		t.Errorf("global lockout = %v exceeds the cap %v", until, loginGlobalLockoutMax)
	}
}

// TestAdminAuthLoginSlotBound pins the concurrent-login semaphore:
// the bounded slots reject overflow and hand the slot back on release.
func TestAdminAuthLoginSlotBound(t *testing.T) {
	a := newAdminAuth()
	for range loginConcurrencyMax {
		if !a.tryLogin() {
			t.Fatal("tryLogin = false below the concurrency bound")
		}
	}
	if a.tryLogin() {
		t.Fatal("tryLogin = true above the concurrency bound")
	}
	a.releaseLogin()
	if !a.tryLogin() {
		t.Fatal("tryLogin = false after one release")
	}
	// Drain every slot, releasing exactly once per acquire.
	for range loginConcurrencyMax {
		a.releaseLogin()
	}
	if len(a.loginSlots) != 0 {
		t.Errorf("%d slots held after balanced acquire/release, want 0", len(a.loginSlots))
	}
}

// TestNewAdminAuthKeyRandom verifies the boot-time key generation never
// leaves a zero key: the constructor panics on RNG failure, so a
// live adminAuth must always carry a non-zero key.
func TestNewAdminAuthKeyRandom(t *testing.T) {
	a := newAdminAuth()
	var zero [32]byte
	if a.key == zero {
		t.Fatal("newAdminAuth key is all zeroes")
	}
}
