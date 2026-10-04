package pool

import (
	"freebuff-proxy/backend/internal/testutil"
	"testing"
)

// Contract sweep: the dashboard "next account" hint is computed
// backend-side (read-only spill-order eligibility) instead of the deleted
// frontend predictNextAccount mirror.
// Red run (pre-track-S tree): no NextEligibleForModel — compile failure.
// Green run: go test ./backend/internal/pool/ -run 'TestNextEligible' -count 1
func TestNextEligibleEmptyPoolNamesNoLane(t *testing.T) {
	p := newTestPool(t)
	if _, ok := p.NextEligibleForModel("", nil); ok {
		t.Error("empty pool hint ok=true, want false (never guess)")
	}
	if _, ok := p.NextEligibleForModel("deepseek/deepseek-v4-flash", nil); ok {
		t.Error("empty pool model hint ok=true, want false")
	}
}

func TestNextEligibleNamesIdleLane(t *testing.T) {
	p := newTestPool(t, testutil.NewMock())
	hint, ok := p.NextEligibleForModel("", nil)
	if !ok {
		t.Fatal("idle pool hint ok=false, want lane 0")
	}
	if hint.Index != 0 {
		t.Errorf("hint index = %d, want 0", hint.Index)
	}
	if hint.Warm {
		t.Error("hint warm=true on a never-admitted session, want false")
	}
}

func TestNextEligibleSkipsLockedLane(t *testing.T) {
	p := newTestPool(t, testutil.NewMock())
	if err := p.LockToken(0); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.NextEligibleForModel("", nil); ok {
		t.Error("fully locked pool hint ok=true, want false (name no lane)")
	}
}
