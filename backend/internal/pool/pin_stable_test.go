package pool

import (
	"context"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"strings"
	"testing"
	"time"
)

// stablePool5 builds a 5-seat pool with stamped identities: seat 3 is hermes,
// seat 4 is vero (the live-ops pair behind this lane). Pins hermes to modelA
// and every other seat to modelB (stable keys), so modelA traffic has exactly
// one eligible lane and the test observes the pin, not the spill order.
func stablePool5(t *testing.T, mocks []*testutil.MockUpstream) *Pool {
	t.Helper()
	p := newTestPoolCfg(t, nil, mocks...)
	ids := []string{"acct-akmal", "acct-bima", "acct-citra", "acct-hermes", "acct-vero"}
	emails := []string{"akmal@example.com", "bima@example.com", "citra@example.com", "hermes@example.com", "vero@example.com"}
	for i := range mocks {
		p.SetTokenAccountInfo(i, emails[i], ids[i])
	}
	pins := map[string]string{}
	for _, id := range ids {
		pins[id] = modelB
	}
	pins["acct-hermes"] = modelA
	cfg := p.cfg.Load()
	next := *cfg
	next.PinModel = pins
	p.SetConfig(&next)
	return p
}

// TestStablePinSurvivesQuarantineShift is the lane's core proof: with hermes
// pinned (stable key) and seats 0-2 removed one by one (the quarantine-shift
// that reindexed hermes 3→0 and vero 4→1 in live ops), the pin still resolves
// to the hermes account — never to the slot number it used to sit in.
func TestStablePinSurvivesQuarantineShift(t *testing.T) {
	mocks := make([]*testutil.MockUpstream, 5)
	for i := range mocks {
		mocks[i] = testutil.NewMock()
		t.Cleanup(mocks[i].Close)
	}
	p := stablePool5(t, mocks)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	lease, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("acquire %s pre-shift: %v", modelA, err)
	}
	if lease.Token != 3 {
		t.Fatalf("pre-shift acquire leased token %d, want pinned seat 3 (hermes)", lease.Token)
	}
	p.LeaseRelease(lease)

	// Drop seats 0, 1, 2 (each removal reindexes): hermes 3→0, vero 4→1.
	for drop := 0; drop < 3; drop++ {
		if err := p.RemoveTokenAt(0); err != nil {
			t.Fatalf("RemoveTokenAt(0) #%d: %v", drop, err)
		}
	}
	if got := p.TokenCount(); got != 2 {
		t.Fatalf("TokenCount = %d, want 2 survivors", got)
	}

	snaps := p.Snapshot()
	if len(snaps) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(snaps))
	}
	if snaps[0].Email != "hermes@example.com" || snaps[0].AccountID != "acct-hermes" {
		t.Fatalf("slot 0 = %s/%s, want hermes (3→0)", snaps[0].Email, snaps[0].AccountID)
	}
	if snaps[1].Email != "vero@example.com" {
		t.Fatalf("slot 1 = %s, want vero (4→1)", snaps[1].Email)
	}
	if snaps[0].PinnedModel != modelA {
		t.Errorf("hermes PinnedModel = %q, want %s (pin must follow the account)", snaps[0].PinnedModel, modelA)
	}
	if snaps[1].PinnedModel != modelB {
		t.Errorf("vero PinnedModel = %q, want %s", snaps[1].PinnedModel, modelB)
	}

	lease, err = p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("acquire %s post-shift: %v", modelA, err)
	}
	if lease.Token != 0 {
		t.Errorf("post-shift acquire leased token %d, want 0 (hermes, retargeted by identity)", lease.Token)
	}
	p.LeaseRelease(lease)
}

// TestLegacyIndexPinMigrates pins the read-time migration: a stored "1:..."
// entry translates against the CURRENT order (resolving the seated account's
// stable key, never caching the index), and RewritePinValue persists the
// stable form.
func TestLegacyIndexPinMigrates(t *testing.T) {
	mocks := []*testutil.MockUpstream{testutil.NewMock(), testutil.NewMock(), testutil.NewMock()}
	for _, m := range mocks {
		t.Cleanup(m.Close)
	}
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.PinModel = map[string]string{"1": modelB}
	}, mocks...)
	p.SetTokenAccountInfo(0, "akmal@example.com", "acct-akmal")
	p.SetTokenAccountInfo(1, "bima@example.com", "acct-bima")
	p.SetTokenAccountInfo(2, "citra@example.com", "acct-citra")

	idx, stable, err := p.ResolvePinTarget("1")
	if err != nil {
		t.Fatalf("ResolvePinTarget(1): %v", err)
	}
	if idx != 1 || stable != "acct-bima" {
		t.Errorf("ResolvePinTarget(1) = (%d, %q), want (1, acct-bima)", idx, stable)
	}
	snaps := p.Snapshot()
	if snaps[1].PinnedModel != modelB {
		t.Errorf("slot 1 PinnedModel = %q, want %s (legacy entry applies to current seat)", snaps[1].PinnedModel, modelB)
	}
	if snaps[0].PinnedModel != "" || snaps[2].PinnedModel != "" {
		t.Errorf("neighbors pinned = %q/%q, want unpinned", snaps[0].PinnedModel, snaps[2].PinnedModel)
	}

	rewritten, translated, err := p.RewritePinValue("1:" + modelB)
	if err != nil {
		t.Fatalf("RewritePinValue: %v", err)
	}
	if rewritten != "acct-bima:"+modelB {
		t.Errorf("rewritten = %q, want stable form", rewritten)
	}
	if len(translated) != 1 || translated[0] != "1->acct-bima" {
		t.Errorf("translated = %v, want [1->acct-bima]", translated)
	}
	// Unresolvable entries persist verbatim for the read-time path.
	rewritten, _, err = p.RewritePinValue("9:" + modelB)
	if err != nil {
		t.Fatalf("RewritePinValue(out-of-range): %v", err)
	}
	if rewritten != "9:"+modelB {
		t.Errorf("out-of-range rewritten = %q, want verbatim", rewritten)
	}
}

// TestDeadAccountPinRefuses pins fail-closed: a stable pin for an account
// that left the pool refuses resolution (never entry 0), matches no slot,
// and cannot manufacture or escape the fail-fast verdict — the pinned model's
// request is refused with zero upstream contact, never spilled onto slot 0.
func TestDeadAccountPinRefuses(t *testing.T) {
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock1 := testutil.NewMock()
	defer mock1.Close()
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.PinModel = map[string]string{
			"acct-akmal": modelB,
			"acct-bima":  modelB,
			"ghost-acct": modelA,
		}
	}, mock0, mock1)
	p.SetTokenAccountInfo(0, "akmal@example.com", "acct-akmal")
	p.SetTokenAccountInfo(1, "bima@example.com", "acct-bima")

	if _, _, err := p.ResolvePinTarget("ghost-acct"); err == nil {
		t.Fatal("ResolvePinTarget(ghost-acct) succeeded, want refusal (never slot 0)")
	} else if !strings.Contains(err.Error(), "ghost-acct") {
		t.Errorf("refusal = %q, want it to name the key", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := p.Acquire(ctx, modelA); err == nil {
		t.Fatal("acquire with all live slots pinned away succeeded, want fail-fast")
	} else if !strings.Contains(err.Error(), "no account pinned to model") {
		t.Errorf("acquire error = %q, want the pin fail-fast", err)
	}
	if n := mock0.SessionCreatesSnapshot() + mock1.SessionCreatesSnapshot(); n != 0 {
		t.Errorf("session creates during refused acquire = %d, want 0 (no spill, no contact)", n)
	}
	for _, s := range p.Snapshot() {
		if s.PinnedModel == modelA {
			t.Errorf("slot %d shows PinnedModel %q for a dead account's model", s.Token, s.PinnedModel)
		}
	}
}

// TestEmailPinSurvivesIDBackfill pins the alias rule: an email pin keeps
// matching after the account_id backfills (the id is canonical, the email a
// durable alias), so early operator pins do not die when identity arrives.
func TestEmailPinSurvivesIDBackfill(t *testing.T) {
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock1 := testutil.NewMock()
	defer mock1.Close()
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.PinModel = map[string]string{"hermes@example.com": modelA}
	}, mock0, mock1)
	p.SetTokenAccountInfo(0, "hermes@example.com", "")

	if got := p.Snapshot()[0].PinnedModel; got != modelA {
		t.Fatalf("email-only PinnedModel = %q, want %s", got, modelA)
	}
	// The id backfills; the email pin must keep matching.
	p.SetTokenAccountInfo(0, "hermes@example.com", "acct-hermes")
	if got := p.Snapshot()[0].PinnedModel; got != modelA {
		t.Errorf("post-backfill PinnedModel = %q, want %s (email alias durable)", got, modelA)
	}
	if idx, _, err := p.ResolvePinTarget("hermes@example.com"); err != nil || idx != 0 {
		t.Errorf("ResolvePinTarget(email) = (%d, %v), want (0, nil)", idx, err)
	}
}
