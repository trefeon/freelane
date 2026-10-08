package pool

import (
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"testing"
)

// priceAccount stamps a Freebucks quote on the lane's session: the price the
// vendor announced for `model`, plus a balance. This is the only input the
// cost signal has — the proxy never invents a price.
func priceAccount(t *testing.T, p *Pool, idx int, price, balance float64) {
	t.Helper()
	toks := p.roster.Load()
	tok := (*toks)[idx]
	snap := tok.session.Snapshot()
	snap.Freebucks = &upstream.FreebucksInfo{
		Balance: balance,
		Prices:  map[string]float64{modelA: price},
	}
	tok.session.UpdateQuotaFromProbe(&upstream.SessionState{Freebucks: snap.Freebucks})
}

// TestCheapestPolicyUsesRealAccountQuotes is the end-to-end keeper for
// cost-aware routing. Before the fix, defaultRouteStats filled only
// LiveTurns/Queued/SpendDay, so every lane ranked "cost unknown" and
// ROUTING_POLICY=cheapest collapsed to strict index order — the policy was
// inert. It must now rank on each account's own announced price.
func TestCheapestPolicyUsesRealAccountQuotes(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.RoutingPolicy = "cheapest"
		c.SlotsPerAccount = 1
	}, mock0, mock1)

	// Account #1 is the expensive lane, account #2 the cheap one.
	priceAccount(t, p, 0, 5, 100)
	priceAccount(t, p, 1, 1, 100)

	got := p.routeOrder(modelA, []int{0, 1})
	if len(got) != 2 || got[0] != 1 || got[1] != 0 {
		t.Fatalf("cheapest order = %v, want [1 0] (cheapest account first)", got)
	}
}

// TestCheapestRanksUnpricedLaneLast pins the safety rule: an account whose
// quote does not price the model is UNKNOWN, and unknown must rank last —
// missing data must never promote a lane onto a cost-routed walk.
func TestCheapestRanksUnpricedLaneLast(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.RoutingPolicy = "cheapest"
		c.SlotsPerAccount = 1
	}, mock0, mock1)

	// Only account #1 prices the model; account #2 carries no quote at all.
	priceAccount(t, p, 0, 5, 100)

	got := p.routeOrder(modelA, []int{0, 1})
	if len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("cheapest order = %v, want [0 1] (unpriced lane ranks last)", got)
	}
}
