package pool

import "time"

// NextEligible is the dashboard "next account" hint: the head of the
// spill walk for model, computed read-only from the current roster.
//
// It mirrors spillOrder eligibility (locked → lift-aware quarantine →
// pin-excluded → Freebucks-capped lanes filtered, strictly positional,
// full-chain fallback when every lane filters) WITHOUT mutating anything:
// no pinSkips increments (spillOrder's eligible() counts a skip per
// filtered lane), no quarantine lifts, no probe marks. A hint must never
// perturb the counters the dashboard itself renders.
//
// model "" means any-model: pinned lanes are reserved for their model and
// are skipped. An empty/unresolvable request returns ok=false and the
// caller renders the rule text without a name (never a guess).
//
// Pure read: safe to call from the dashboard poll path.
type NextEligible struct {
	Index       int
	Email       string
	AccountID   string
	Warm        bool
	PinnedModel string
}

// NextEligibleForModel names the head-of-walk lane for model.
// ok=false when no lane can be named (empty pool, ambiguous pins, or no
// eligible lane after the full-chain fallback — the caller renders the
// rule text, never a name).
func (p *Pool) NextEligibleForModel(model string, pins map[string]string) (hint NextEligible, ok bool) {
	toks := p.roster.Load()
	if toks == nil || len(*toks) == 0 {
		return NextEligible{}, false
	}
	cfg := p.cfg.Load()

	// Any-model resolution: unanimous pins select their model, split pins
	// are ambiguous (never guess which model the next request carries).
	resolved := model
	if model == "" && len(pins) > 0 {
		dup := map[string]bool{}
		distinct := []string{}
		for idx, tok := range *toks {
			m := p.pinForToken(tok, idx, pins)
			if m == "" {
				continue
			}
			if !dup[m] {
				dup[m] = true
				distinct = append(distinct, m)
			}
		}
		switch len(distinct) {
		case 0:
			// Pins exist but match no live account: any-model still walks
			// the unpinned lanes.
		case 1:
			resolved = distinct[0]
		default:
			return NextEligible{}, false
		}
	}

	eligible := func(idx int) bool {
		tok := (*toks)[idx]
		if tok.locked.Load() {
			return false
		}
		if q := tok.quarantine.Load(); q != nil {
			// Lift-aware, read-only: an expired temporary ban rejoins the
			// order, but this hint never clears the marker (spillOrder's
			// clearLiftedQuarantine owns the mutation).
			if q.liftAt.IsZero() || !q.liftAt.Before(time.Now()) {
				return false
			}
		}
		if p.pinnedOut(cfg, tok, idx, modelOrAny(model, resolved)) {
			return false
		}
		if capped, _ := freebucksCapped(tok, modelOrAny(model, resolved)); capped {
			return false
		}
		return true
	}

	for idx := range *toks {
		if !eligible(idx) {
			continue
		}
		tok := (*toks)[idx]
		ss := tok.session.Snapshot()
		return NextEligible{
			Index:       idx,
			Email:       tok.Email(),
			AccountID:   tok.AccountID(),
			Warm:        ss.Status == "active" && ss.InstanceID != "",
			PinnedModel: p.pinForToken(tok, idx, pins),
		}, true
	}
	// Every lane filtered: the walk still visits each account once (spill
	// fallback), but a hint that names a filtered lane would be a lie —
	// the turn it predicts would refuse. Name no lane.
	return NextEligible{}, false
}

// modelOrAny resolves the effective walk model: the requested model, or the
// unanimous-pin resolution for any-model requests.
func modelOrAny(requested, resolved string) string {
	if requested != "" {
		return requested
	}
	return resolved
}
