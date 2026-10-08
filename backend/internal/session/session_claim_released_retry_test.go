package session

import (
	"context"
	"freebuff-proxy/backend/internal/testutil"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// TestReleasedClaimRetrySuccessDoesNotHardDownModel pins the fail-fast memory
// to the shape that earns it. A status-form purchase_claim_released rotates
// the claim and retries once; when that retry ADMITS, the purchase is fine
// and nothing should be remembered.
//
// The bug: the memory was recorded before the retry, so a token that proved
// it could admit on the fresh claim still had that model blocked for
// claimReleasedTTL — every later request failing fast with a synthetic 409
// and zero upstream contact. A single transient refusal caused a ~5 minute
// self-inflicted outage.
func TestReleasedClaimRetrySuccessDoesNotHardDownModel(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mgr := newTestManager(t, mock)

	var creates atomic.Int32
	mock.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusOK, map[string]any{"status": "active", "instanceId": "inst-1"})
			return
		}
		if creates.Add(1) == 1 {
			// First admission: the released-claim refusal.
			writeJSON(w, http.StatusConflict, map[string]any{
				"status": "purchase_claim_released",
			})
			return
		}
		// Rotated retry: the fresh claim admits.
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "active",
			"instanceId": "inst-2",
			"expiresAt":  time.Now().Add(30 * time.Minute).Format(time.RFC3339),
		})
	}

	// First call: rotates the claim and succeeds on the retry.
	if _, err := mgr.EnsureSessionForModel(context.Background(), "deepseek/deepseek-v4-flash"); err != nil {
		t.Fatalf("first admission after a released claim: %v (the rotated retry must admit)", err)
	}

	// The decisive assertion: a LATER request must reach upstream, not be
	// served the remembered fail-fast. Force the cache stale so it has to
	// admit again, and assert a POST actually happened.
	mgr.Invalidate()
	creates.Store(1) // arm the same released-then-succeeds shape
	if _, err := mgr.EnsureSessionForModel(context.Background(), "deepseek/deepseek-v4-flash"); err != nil {
		t.Fatalf("second admission: %v (a token that admits on the rotated claim must not be fail-fasted)", err)
	}
	if got := creates.Load(); got < 2 {
		t.Fatalf("upstream POSTs on the second admission = %d, want >=2: the model was fail-fasted from memory instead of re-probed", got-1)
	}
}
