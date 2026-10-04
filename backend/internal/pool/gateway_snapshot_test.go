package pool

// LB-1 regression: gateway() must return an isolated snapshot, not a live
// pointer. Pre-fix, SetRoutePolicy/SetRouteStats/SetAliases mutate the same
// struct Acquire readers use lock-free via routeOrder.

import (
	"sync"
	"testing"
)

func TestGatewaySnapshotIsolated(t *testing.T) {
	p := newSmartTestPool(t, nil)
	snap := p.gateway()
	if snap.policy != RouteFallback && snap.policy != "" {
		t.Fatalf("initial snapshot policy = %q, want fallback/empty", snap.policy)
	}
	p.SetRoutePolicy(RouteCheapest)
	p.SetRouteStats(func(model string) []LaneStat { return nil })
	if err := p.SetAliases(map[string]string{"virtual-x": modelA}); err != nil {
		t.Fatalf("SetAliases: %v", err)
	}
	if snap.policy == RouteCheapest {
		t.Errorf("snapshot policy followed SetRoutePolicy: live pointer, want isolated copy")
	}
	if snap.statsFn != nil {
		t.Errorf("snapshot statsFn followed SetRouteStats: live pointer, want isolated copy")
	}
	if len(snap.aliases) != 0 {
		t.Errorf("snapshot aliases = %v, want empty (isolated copy)", snap.aliases)
	}
}

func TestGatewayConcurrentRouteAndReconfig(t *testing.T) {
	p := newSmartTestPool(t, nil)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				_ = p.routeOrder(modelA, []int{0})
				_ = p.resolveModel(modelA)
				_ = p.breakerReg().For(modelA, 0).Allow()
				_ = p.keyRotation().Cooling(modelA, 0)
			}
		}()
	}
	for range 50 {
		p.SetRoutePolicy(RouteCheapest)
		p.SetRouteStats(func(model string) []LaneStat { return nil })
		_ = p.SetAliases(map[string]string{"virtual-x": modelA})
		p.SetRoutePolicy(RouteFallback)
	}
	wg.Wait()
}
