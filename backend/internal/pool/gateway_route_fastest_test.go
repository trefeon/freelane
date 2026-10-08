package pool

import (
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"testing"
	"time"
)

// TestFastestPolicyRanksOnRecordedTTFB is the end-to-end keeper for
// ROUTING_POLICY=fastest. Nothing used to record a per-account latency, so
// every lane arrived Cold and the policy collapsed to strict index order.
// A lane with a recorded estimate must now rank ahead of one that has never
// been measured (cold-first: an unmeasured lane may be the fastest, and it
// has to be measured before it can be ranked).
//
// The estimate is seeded rather than produced by a live chat: a wall-clock
// chat makes this a timing test, and the recording mechanism is covered
// deterministically in TestTurnBodyRecordsTTFBOnce.
func TestFastestPolicyRanksOnRecordedTTFB(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.RoutingPolicy = "fastest"
		c.SlotsPerAccount = 2
	}, mock0, mock1)

	// Account #1 has served (measured); account #2 has not (cold).
	(*p.roster.Load())[0].ttfb.record(50 * time.Millisecond)

	stats := p.defaultRouteStats(modelA)
	if len(stats) != 2 {
		t.Fatalf("stats len = %d, want 2", len(stats))
	}
	if stats[0].Cold || stats[0].TTFT != 50*time.Millisecond {
		t.Fatalf("account #1 stats = %+v, want TTFT 50ms and not Cold", stats[0])
	}
	if !stats[1].Cold {
		t.Fatalf("account #2 stats = %+v, want Cold (never measured)", stats[1])
	}

	got := p.routeOrder(modelA, []int{0, 1})
	if len(got) != 2 || got[0] != 1 {
		t.Fatalf("fastest order = %v, want the cold lane first", got)
	}
}
