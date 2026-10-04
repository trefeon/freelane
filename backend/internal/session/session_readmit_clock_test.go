package session

// LB-3 regression: the re-admit lead/grace classification must use the
// manager's injectable clock (m.now), not the wall clock. Pre-fix,
// reAdmitDue(..., time.Now()) made the trigger depend on wall time, so a
// test with a fixed fake clock could not drive the classification.

import (
	"context"
	"freebuff-proxy/backend/internal/testutil"
	"testing"
	"time"
)

func TestReAdmitTriggerUsesInjectedClock(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)
	mgr := newTestManager(t, mock)
	// Fake clock 24h in the future: under the WALL clock the session below
	// expires ~24h out (far outside any lead window → no trigger); under the
	// FAKE clock it expires in 50s (inside the 60s lead → trigger fires).
	fixed := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	mgr.now = func() time.Time { return fixed }
	mgr.SetReAdmitLead(60 * time.Second)
	mgr.SetSessionStateForTest("active", "inst-old", "", fixed.Add(50*time.Second), time.Time{})
	before := mock.SessionCreatesSnapshot()
	inst, err := mgr.EnsureSessionForModel(context.Background(), "")
	if err != nil {
		t.Fatalf("EnsureSessionForModel: %v", err)
	}
	if inst == "" {
		t.Fatalf("EnsureSessionForModel returned empty instance")
	}
	if got := mock.SessionCreatesSnapshot(); got <= before {
		t.Errorf("session creates = %d (before %d): re-admit never triggered under fake clock, want ≥1 create", got, before)
	}
}
