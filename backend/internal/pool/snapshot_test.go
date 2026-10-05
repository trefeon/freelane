package pool

import (
	"context"
	"encoding/json"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"net/http"
	"testing"
	"time"
)

// TestSnapshotClearsStaleFieldsWithoutInstance pins the pool snapshot half:
// a token row with no live instance must not carry a stale Model or
// Remaining. The session layer stashes the last-seen countdown across
// invalidation by design (quota/glmPromo/remainingMs survive commit(nil) for
// the restart-resume path), so the pool must zero the live-session fields
// when there is no instance to attach them to.
//
// Repro: admit a session whose body carries remainingMs, drop the cache
// (Invalidate, no DELETE), and read the row. Model is already "" on a
// nil-state snapshot (session half does NOT reproduce); Remaining renders
// the stashed countdown (pool half reproduces).
func TestSnapshotClearsStaleFieldsWithoutInstance(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	// Serve an active admission carrying the wire countdown, like the real
	// upstream does (the stock mock body omits remainingMs).
	mock.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":      "active",
			"instanceId":  "inst-stale-repro",
			"expiresAt":   time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339),
			"remainingMs": 3600000,
		})
	}
	p := newTestPool(t, mock)
	ctx := context.Background()

	lease, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("healthy acquire: %v", err)
	}
	p.LeaseRelease(lease)

	// Drop the cached session without an upstream DELETE: the row now has
	// no live instance, but the stashed countdown survives in the manager.
	(*p.roster.Load())[0].session.Invalidate()

	got := p.Snapshot()[0]
	if got.SessionInstanceID != "" {
		t.Fatalf("SessionInstanceID = %q, want empty (setup did not drop the session)", got.SessionInstanceID)
	}
	if got.SessionModel != "" {
		t.Errorf("SessionModel = %q with no live instance, want empty (stale model)", got.SessionModel)
	}
	if got.SessionRemainingSeconds != 0 {
		t.Errorf("SessionRemainingSeconds = %d with no live instance, want 0 (stale countdown)", got.SessionRemainingSeconds)
	}
	if !got.SessionExpiresAt.IsZero() {
		t.Errorf("SessionExpiresAt = %v with no live instance, want zero (stale expiry)", got.SessionExpiresAt)
	}
}

// TestSnapshotExpiredClearsLiveFields pins the expired-row contract: a row
// whose expiry and grace both passed (stale "active" cache, polls stopped)
// reports status "expired" with no live-session facts — instance, model,
// countdown, expiry, and queue facts all read like IDLE. Every terminal
// path (Invalidate/commit(nil), poll past-grace, store load) drops the
// slot, so the synthesized terminal state must match instead of parading
// the dead cache values.
//
// Repro: plant a stale active cache aged past grace and read the row.
func TestSnapshotExpiredClearsLiveFields(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	(*p.roster.Load())[0].session.SetSessionStateForTest(
		"active", "inst-expired-repro", modelA,
		time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour),
	)

	got := p.Snapshot()[0]
	if got.SessionStatus != "expired" {
		t.Fatalf("SessionStatus = %q, want expired (setup did not age the session past grace)", got.SessionStatus)
	}
	if got.SessionInstanceID != "" {
		t.Errorf("SessionInstanceID = %q on an expired row, want empty (dead session must read like IDLE)", got.SessionInstanceID)
	}
	if got.SessionModel != "" {
		t.Errorf("SessionModel = %q on an expired row, want empty (stale model)", got.SessionModel)
	}
	if got.SessionRemainingSeconds != 0 {
		t.Errorf("SessionRemainingSeconds = %d on an expired row, want 0 (stale countdown)", got.SessionRemainingSeconds)
	}
	if !got.SessionExpiresAt.IsZero() {
		t.Errorf("SessionExpiresAt = %v on an expired row, want zero (stale expiry)", got.SessionExpiresAt)
	}
	if got.SessionQueuePosition != 0 || got.SessionQueueDepth != 0 {
		t.Errorf("SessionQueuePosition/Depth = %d/%d on an expired row, want 0/0 (stale queue facts)",
			got.SessionQueuePosition, got.SessionQueueDepth)
	}
}

// TestSnapshotGraceKeepsLiveFields guards the other side of the same line:
// a row inside the grace drain still serves in-flight runs, so it keeps its
// live-session facts. Only the terminal "expired" state reads like IDLE.
func TestSnapshotGraceKeepsLiveFields(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	(*p.roster.Load())[0].session.SetSessionStateForTest(
		"active", "inst-grace-live", modelA,
		time.Now().Add(-time.Hour), time.Now().Add(30*time.Minute),
	)

	got := p.Snapshot()[0]
	if got.SessionStatus != "grace" {
		t.Fatalf("SessionStatus = %q, want grace (setup did not land inside the drain window)", got.SessionStatus)
	}
	if got.SessionInstanceID != "inst-grace-live" {
		t.Errorf("SessionInstanceID = %q in grace, want inst-grace-live (drain row stays usable)", got.SessionInstanceID)
	}
	if got.SessionModel != modelA {
		t.Errorf("SessionModel = %q in grace, want %q", got.SessionModel, modelA)
	}
}

// TestCloneStringsDetaches pins the copy contract: nil/empty stays nil
// (omitempty shape unchanged), and a non-empty clone never aliases the
// source slice.
func TestCloneStringsDetaches(t *testing.T) {
	if got := cloneStrings(nil); got != nil {
		t.Errorf("cloneStrings(nil) = %v, want nil", got)
	}
	if got := cloneStrings([]string{}); got != nil {
		t.Errorf("cloneStrings(empty) = %v, want nil", got)
	}
	src := []string{"vpn", "proxy"}
	got := cloneStrings(src)
	src[0] = "mutated"
	if got[0] != "vpn" {
		t.Errorf("clone aliases source: got %v after source mutation", got)
	}
}

// TestSnapshotCarriesCountryMismatchFields pins the mismatch surfacing: a
// remembered country block overrides the session view with the blocking
// country + reason + privacy signals, detached from the live error.
func TestSnapshotCarriesCountryMismatchFields(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.CountryCode = "US"
	p := newTestPool(t, mock)

	cbe := &upstream.CountryBlockedError{
		CountryCode:        "XX",
		CountryBlockReason: "anonymized_or_unknown_country",
		IpPrivacySignals:   []string{"vpn", "proxy"},
	}
	p.CooldownTokenCountryBlocked(0, cbe)
	snap := p.Snapshot()[0]
	if snap.CountryCode != "XX" {
		t.Errorf("CountryCode = %q, want remembered block XX", snap.CountryCode)
	}
	if snap.CountryBlockReason != "anonymized_or_unknown_country" {
		t.Errorf("CountryBlockReason = %q, want the remembered reason", snap.CountryBlockReason)
	}
	if len(snap.IPPrivacySignals) != 2 || snap.IPPrivacySignals[0] != "vpn" || snap.IPPrivacySignals[1] != "proxy" {
		t.Errorf("IPPrivacySignals = %v, want [vpn proxy]", snap.IPPrivacySignals)
	}
	// Detached: mutating the live error must not rewrite the snapshot.
	cbe.IpPrivacySignals[0] = "mutated"
	if snap.IPPrivacySignals[0] != "vpn" {
		t.Errorf("snapshot aliases the live block: %v", snap.IPPrivacySignals)
	}
}

// TestSnapshotOmitsAbsentMismatchFields pins the clean-account shape: no
// block, no signals - the warning fields stay empty (omitempty omits them
// on the wire).
func TestSnapshotOmitsAbsentMismatchFields(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	snap := p.Snapshot()[0]
	if snap.CountryBlockReason != "" {
		t.Errorf("CountryBlockReason = %q, want empty with no block", snap.CountryBlockReason)
	}
	if snap.IPPrivacySignals != nil {
		t.Errorf("IPPrivacySignals = %v, want nil with no signals", snap.IPPrivacySignals)
	}
}
