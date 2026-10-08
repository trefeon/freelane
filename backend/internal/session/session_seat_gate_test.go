package session

import (
	"context"
	"errors"
	"freebuff-proxy/backend/internal/testutil"
	"testing"
)

const (
	gateModelA = "deepseek/deepseek-v4-flash"
	gateModelB = "openai/gpt-6-luna"
)

// TestSeatGateRefusesRotationInsteadOfSuperseding is the regression guard for
// the live cross-model session loss: releaseHeldSlotForTarget consulted the
// seat gate, and when the gate said "busy" it skipped the DELETE — but
// refresh then called adoptOrCreate unconditionally, so the replacement
// admission POST still went out and rewrote active_instance_id, 409ing the
// in-flight turn (observed live: "slot released on model switch ...
// status=ended" followed by 409 session_superseded).
//
// The gate must now REFUSE the rotation: no DELETE and no POST.
func TestSeatGateRefusesRotationInsteadOfSuperseding(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)
	m := newTestManager(t, mock)
	ctx := context.Background()

	// Hold a usable session on the other model.
	if _, err := m.EnsureSessionForModel(ctx, gateModelA); err != nil {
		t.Fatalf("EnsureSessionForModel(%s): %v", gateModelA, err)
	}
	heldID := m.Snapshot().InstanceID

	// Seat busy: the gate reports an in-flight turn.
	m.SetReAdmitGate(func() bool { return false })

	createsBefore := mock.SessionCreates
	endsBefore := mock.SessionEndsSnapshot()

	_, err := m.EnsureSessionForModel(ctx, gateModelB)
	if !errors.Is(err, ErrAccountSessionInUse) {
		t.Fatalf("cross-model refresh err = %v, want ErrAccountSessionInUse (the rotation must be refused, not performed)", err)
	}

	// The decisive assertion: NO admission POST may happen. The old
	// behavior deleted nothing yet still admitted, which is what
	// superseded the in-flight session.
	if got := mock.SessionCreates; got != createsBefore {
		t.Errorf("session POSTs = %d, want %d: a refused rotation must not admit (this is the supersede that 409'd the in-flight turn)", got, createsBefore)
	}
	// The held session must be intact and still bound to the other model.
	if got := m.Snapshot().InstanceID; got != heldID {
		t.Errorf("held instance = %q, want %q unchanged", got, heldID)
	}
	if got := m.Snapshot().Model; got != gateModelA {
		t.Errorf("held model = %q, want %q unchanged", got, gateModelA)
	}
	if got := mock.SessionEndsSnapshot(); got != endsBefore {
		t.Errorf("session DELETEs = %d, want %d: the gate refuses the DELETE too", got, endsBefore)
	}
}

// TestSeatGateAllowsRotationWhenIdle is the positive half: with the seat free
// the rotation proceeds exactly as before — DELETE the old row, then admit.
func TestSeatGateAllowsRotationWhenIdle(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)
	m := newTestManager(t, mock)
	ctx := context.Background()

	if _, err := m.EnsureSessionForModel(ctx, gateModelA); err != nil {
		t.Fatalf("EnsureSessionForModel(%s): %v", gateModelA, err)
	}
	m.SetReAdmitGate(func() bool { return true })

	if _, err := m.EnsureSessionForModel(ctx, gateModelB); err != nil {
		t.Fatalf("cross-model refresh with a free seat: %v (the rotation must proceed)", err)
	}
	if got := m.Snapshot().Model; got != gateModelB {
		t.Errorf("model after rotation = %q, want %q", got, gateModelB)
	}
}

// TestParkedWaiterNeverInheritsForeignModelSession covers the other half of
// the single-flight: the leader refuses the rotation, and the waiter that
// parked behind it must refuse too.
//
// The single-flight is shared across models, and the ERROR path re-read the
// cached state without a modelsMatch check (the success path loops and does
// check). Before the fix, a modelB waiter whose modelA leader failed was
// handed model A's instance — and the refusal fix is precisely what makes
// that leader fail, so the two bugs compound.
func TestParkedWaiterNeverInheritsForeignModelSession(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)
	m := newTestManager(t, mock)
	ctx := context.Background()

	if _, err := m.EnsureSessionForModel(ctx, gateModelA); err != nil {
		t.Fatalf("EnsureSessionForModel(%s): %v", gateModelA, err)
	}
	heldID := m.Snapshot().InstanceID

	// Seat busy: the rotation is refused.
	m.SetReAdmitGate(func() bool { return false })

	// Drive the waiter branch deterministically instead of racing a real
	// leader: mark the manager as already refreshing so the next caller
	// parks on refreshCh. A leader goroutine would NOT fire testWaiterPark —
	// it takes the "we are the refresher" branch — so waiting on that hook
	// before launching anything would deadlock.
	parked := make(chan struct{}, 1)
	m.testWaiterPark = func() {
		select {
		case parked <- struct{}{}:
		default:
		}
	}
	m.mu.Lock()
	m.refreshing = true
	m.refreshErr = nil
	ch := make(chan struct{})
	m.refreshCh = ch
	m.mu.Unlock()

	type res struct {
		instance string
		err      error
	}
	waiterCh := make(chan res, 1)
	go func() {
		i, err := m.EnsureSessionForModel(ctx, gateModelB)
		waiterCh <- res{i, err}
	}()
	<-parked // the caller is parked on refreshCh

	// The leader finished and refused the rotation. Clear refreshing first:
	// the waiter must be able to become the next refresher, or it would
	// re-park on the closed channel forever.
	m.mu.Lock()
	m.refreshing = false
	m.refreshErr = ErrAccountSessionInUse
	m.refreshCh = nil
	m.mu.Unlock()
	close(ch)

	r := <-waiterCh
	if !errors.Is(r.err, ErrAccountSessionInUse) {
		t.Errorf("waiter err = %v, want ErrAccountSessionInUse", r.err)
	}
	if r.instance == heldID {
		t.Errorf("waiter was handed model A's instance %q (the foreign session the refusal exists to protect)", heldID)
	}
}
