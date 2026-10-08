// gateway.go - universal-gateway Phase 2 pool integration: breaker gate,
// key rotation, routing policies, and alias expansion.
//
// All four machines default to today's behavior — closed breakers, strict
// index order, fallback policy, no aliases — so green paths are unchanged:
// failover and reordering only engage after failures (breaker/keypool) or
// explicit opt-in (SetRoutePolicy/SetAliases). Pool isolation per account
// holds: every machine keys by (model, account) and never moves state
// across accounts.
package pool

import (
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/upstream"
	"maps"
	"time"
)

// gatewayState carries the Phase-2 routing machines. It lives behind gwMu;
// the Acquire hot path takes at most one lock per call (gateway snapshot)
// and never blocks on stats (the stats func must be non-blocking and may
// return nil).
type gatewayState struct {
	breakers *BreakerRegistry
	keys     *KeyPool
	policy   RoutePolicy
	statsFn  func(model string) []LaneStat
	aliases  map[string]string
}

// gateway snapshots the routing configuration for one Acquire. The
// breakers/keys machines are internally locked and safely shared; the
// policy/statsFn/aliases configuration is value-copied (aliases cloned)
// so a concurrent SetRoutePolicy/SetRouteStats/SetAliases cannot move a
// snapshot an Acquire already holds.
func (p *Pool) gateway() gatewayState {
	p.gwMu.Lock()
	defer p.gwMu.Unlock()
	if p.gw == nil {
		p.gw = &gatewayState{
			breakers: NewBreakerRegistry(),
			keys:     &KeyPool{},
			policy:   RouteFallback,
		}
	}
	snap := *p.gw
	snap.aliases = maps.Clone(p.gw.aliases)
	return snap
}

// breakerReg returns the lane breaker registry (lazy: zero-value test
// pools still gate correctly).
func (p *Pool) breakerReg() *BreakerRegistry {
	return p.gateway().breakers
}

// keyRotation returns the multi-key rotation pool.
func (p *Pool) keyRotation() *KeyPool {
	return p.gateway().keys
}

// SetRoutePolicy opts the pool into a named lane-choice policy
// (RouteFallback default; RouteCheapest/RouteFastest opt-in). It only
// reorders the eligible order — eligibility, buckets, and tail precedence
// are unchanged.
func (p *Pool) SetRoutePolicy(pol RoutePolicy) {
	p.gwMu.Lock()
	defer p.gwMu.Unlock()
	if p.gw == nil {
		p.gw = &gatewayState{breakers: NewBreakerRegistry(), keys: &KeyPool{}}
	}
	if pol == "" {
		pol = RouteFallback
	}
	p.gw.policy = pol
}

// SetRouteStats installs the lane-signal source the cheapest/fastest
// policies rank on. Nil restores no-signal ranking (unknown-last, stable).
// The func must be non-blocking; it runs on the Acquire path.
func (p *Pool) SetRouteStats(fn func(model string) []LaneStat) {
	p.gwMu.Lock()
	defer p.gwMu.Unlock()
	if p.gw == nil {
		p.gw = &gatewayState{breakers: NewBreakerRegistry(), keys: &KeyPool{}}
	}
	p.gw.statsFn = fn
}

// SetAliases installs the virtual-model alias table, compiled (nested,
// cycle-rejected) at load. A bad table fails here and leaves the previous
// table in place — never mid-walk.
func (p *Pool) SetAliases(raw map[string]string) error {
	compiled, err := CompileAliases(raw)
	if err != nil {
		return err
	}
	p.gwMu.Lock()
	defer p.gwMu.Unlock()
	if p.gw == nil {
		p.gw = &gatewayState{breakers: NewBreakerRegistry(), keys: &KeyPool{}}
	}
	p.gw.aliases = compiled
	return nil
}

// resolveModel expands one model through the alias table (nil table =
// identity).
func (p *Pool) resolveModel(model string) string {
	p.gwMu.Lock()
	defer p.gwMu.Unlock()
	if p.gw == nil {
		return model
	}
	return ResolveAlias(p.gw.aliases, model)
}

// routeOrder applies the lane-choice policy to the eligible order.
// Fallback returns the order untouched (today's spill walk, no log line);
// other policies log their verbatim reason. A nil reorder (all lanes
// cooling under rotation) keeps the strict order so exhaustion semantics
// stay today's 429/waiting-room shapes.
func (p *Pool) defaultRouteStats(model string) []LaneStat {
	toks := p.roster.Load()
	if toks == nil || len(*toks) == 0 {
		return nil
	}
	now := time.Now()
	stats := make([]LaneStat, 0, len(*toks))
	for idx, tok := range *toks {
		live, queued, _ := p.slotEntryStats(tok)
		_, spend, _ := p.ledgerSnapshot(idx)
		st := LaneStat{
			Account:   idx,
			LiveTurns: live,
			Queued:    queued,
			SpendDay:  spend.Day,
		}
		// Speed signal for RouteFastest: the lane's own rolling TTFB. A lane
		// with no sample is Cold — it must be measured before it can rank,
		// so the policy walks cold lanes first rather than reading a
		// missing sample as an instant one.
		if ttfb, ok := tok.ttfb.mean(); ok {
			st.TTFT = ttfb
		} else {
			st.Cold = true
		}
		// Cost signal for RouteCheapest. The account's own Freebucks quote
		// is server-sent per session (AGENTS.md 1), so the price is read
		// here rather than synthesized. A model the quote does not price
		// stays HasCost=false, which the policy ranks unknown-LAST: missing
		// data must never promote a lane. EffectiveFreebucksPrices applies
		// the announced repricing schedule and the active off-peak window,
		// and returns the stored map untouched (no allocation) when neither
		// applies.
		if fb := tok.session.Snapshot().Freebucks; fb != nil {
			st.Freebucks = fb.Spendable()
			if prices, _ := EffectiveFreebucksPrices(fb, now); prices != nil {
				if price, ok := prices[model]; ok {
					st.Cost, st.HasCost = price, true
				}
			}
		}
		stats = append(stats, st)
	}
	return stats
}

// applyRoutingPolicy updates gateway routing policy from config.
func (p *Pool) applyRoutingPolicy(cfg *config.Config) {
	if cfg == nil {
		return
	}
	policy := RoutePolicy(cfg.RoutingPolicy)
	switch policy {
	case RouteRoundRobin, RouteLeastBusy, RouteSpendBalanced, RouteCheapest, RouteFastest:
		p.SetRoutePolicy(policy)
	default:
		p.SetRoutePolicy(RouteFallback)
	}
}

func (p *Pool) routeOrder(model string, order []int) []int {
	g := p.gateway()
	if g.policy == "" || g.policy == RouteFallback {
		return order
	}
	if g.policy == RouteRoundRobin {
		out := g.keys.RotateOrder(model, order)
		if out == nil {
			return order
		}
		p.logger.Debug("pool: routing decision", "model", model,
			"policy", string(g.policy), "reason", "rotation: round-robin skipping cooling lanes")
		return out
	}
	var stats []LaneStat
	if g.statsFn != nil {
		stats = g.statsFn(model)
	} else {
		stats = p.defaultRouteStats(model)
	}
	if len(stats) == 0 {
		out := g.keys.RotateOrder(model, order)
		if out == nil {
			return order
		}
		p.logger.Debug("pool: routing decision", "model", model,
			"policy", string(g.policy), "reason", "rotation: round-robin skipping cooling lanes (no signals)")
		return out
	}
	d := g.policy.Reorder(order, stats)
	p.logger.Debug("pool: routing decision", "model", model,
		"policy", string(d.Policy), "reason", d.Reason)
	return d.Order
}

// breakerOpen reports whether the (model, account) lane's breaker rejects
// attempts right now.
func (p *Pool) breakerOpen(model string, account int) bool {
	return !p.breakerReg().For(model, account).Allow()
}

// noteLaneSuccess closes the lane's breaker after a granted lease.
func (p *Pool) noteLaneSuccess(model string, account int) {
	p.breakerReg().For(model, account).RecordSuccess()
}

// noteLaneRateLimit records one lane refusal on both failover machines:
// the breaker counts a consecutive failure, and the rotation pool parks
// the (model, account) lane for the refusal window (429 rotates without
// backoff — the current draw moves on, no sleep). RetryAfter <= 0 takes
// the default window.
func (p *Pool) noteLaneRateLimit(tok *tokenEntry, model string, rle *upstream.RateLimitError) {
	if tok == nil || rle == nil {
		return
	}
	idx := p.indexOfEntry(tok)
	if idx < 0 {
		return
	}
	p.breakerReg().For(model, idx).RecordFailure()
	retryAfter := rle.RetryAfter
	if retryAfter <= 0 && !rle.ResetAt.IsZero() {
		retryAfter = time.Until(rle.ResetAt)
	}
	p.keyRotation().NoteRateLimited(model, idx, retryAfter)
}
