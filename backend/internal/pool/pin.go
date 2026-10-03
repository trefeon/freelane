package pool

import (
	"fmt"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/registry"
	"sort"
	"strconv"
)

// Single-pin routing (PIN_MODEL): each pool account may be pinned to exactly
// one model id. Accounts without an entry serve any model (today's behavior,
// fully backward compatible).
//
// Stable identity: pins are keyed by immutable account key (account_id
// preferred, email fallback — see pinAccountKey), never by roster position,
// so a quarantine removal that reindexes survivors can never retarget a pin.
// All-digit keys are the legacy slot form ("0:..."): accepted and translated
// against the CURRENT roster order on every read (pinForToken, logged once
// per mapping) and rewritten to stable keys on settings-POST writes
// (RewritePinValue). A legacy key never caches an index across calls.

// pinAccountKey returns the immutable account key for one roster entry:
// account_id preferred, email fallback, "" while neither is known (identity
// backfills asynchronously — see asyncAccountInfoFetch).
func pinAccountKey(tok *tokenEntry) string {
	if tok == nil {
		return ""
	}
	if id := tok.AccountID(); id != "" {
		return id
	}
	return tok.Email()
}

// pinForToken returns the effective pinned model for the roster entry at idx:
// a stable-key match first (immune to reindexing), then the legacy numeric
// slot entry translated via the CURRENT order (migration on read — logged
// once per mapping by notePinMigration). "" when the account is unpinned.
//
// A legacy entry whose slot now holds an account with a known key logs the
// translation so the operator can persist the stable form; while the slot's
// identity is still unknown the entry still applies positionally (exactly
// today's behavior) and nothing is logged.
func (p *Pool) pinForToken(tok *tokenEntry, idx int, pins map[string]string) string {
	if len(pins) == 0 || tok == nil {
		return ""
	}
	// Stable match: account_id first, then email — an email pin keeps
	// working after the id backfills (the id is canonical, the email a
	// durable alias). The legacy slot entry below only applies when
	// neither matches, so a migrated map never double-pins.
	if id := tok.AccountID(); id != "" {
		if model, ok := pins[id]; ok {
			return model
		}
	}
	if email := tok.Email(); email != "" {
		if model, ok := pins[email]; ok {
			return model
		}
	}
	legacy := strconv.Itoa(idx)
	model, ok := pins[legacy]
	if !ok {
		return ""
	}
	p.notePinMigration(legacy, tok)
	return model
}

// notePinMigration logs one legacy-index → stable-key translation, once per
// distinct mapping (Snapshot runs on every dashboard poll, so an unguarded
// log would spam). A changed mapping (reindex moved the slot's account)
// logs again — that is exactly the retarget the stable form eliminates.
func (p *Pool) notePinMigration(legacy string, tok *tokenEntry) {
	key := pinAccountKey(tok)
	if key == "" {
		return
	}
	p.pinMigrateMu.Lock()
	defer p.pinMigrateMu.Unlock()
	if p.pinMigrateSeen == nil {
		p.pinMigrateSeen = make(map[string]string)
	}
	if prev, seen := p.pinMigrateSeen[legacy]; seen && prev == key {
		return
	}
	p.pinMigrateSeen[legacy] = key
	p.logger.Info("pool: legacy PIN_MODEL slot migrated to stable account key",
		"slot", legacy, "account_key", key,
		"hint", "persist as \""+key+":<model>\" to survive reindexing")
}

// deadPinKeys lists configured stable keys matching no live roster entry:
// pins for accounts that left (quarantine removal) or never reported
// identity under a mistyped key. They match nothing — routing stays
// fail-closed (ResolvePinTarget refuses them; they never fall through to
// account 0) — and Snapshot logs the set when it changes.
func (p *Pool) deadPinKeys(toks *[]*tokenEntry, pins map[string]string) []string {
	if len(pins) == 0 || toks == nil {
		return nil
	}
	live := make(map[string]struct{}, 2*len(*toks))
	for _, tok := range *toks {
		if tok == nil {
			continue
		}
		if id := tok.AccountID(); id != "" {
			live[id] = struct{}{}
		}
		if email := tok.Email(); email != "" {
			live[email] = struct{}{}
		}
	}
	var dead []string
	for key := range pins {
		if config.IsLegacyPinKey(key) {
			continue
		}
		if _, ok := live[key]; !ok {
			dead = append(dead, key)
		}
	}
	sort.Strings(dead)
	return dead
}

// noteDeadPins logs the dead-pin set when it changes (same spam guard as
// notePinMigration): an operator acting on a stale key must see it, but not
// on every poll.
func (p *Pool) noteDeadPins(dead []string) {
	joined := ""
	for i, k := range dead {
		if i > 0 {
			joined += ";"
		}
		joined += k
	}
	p.pinMigrateMu.Lock()
	defer p.pinMigrateMu.Unlock()
	if joined == p.pinDeadLogged {
		return
	}
	p.pinDeadLogged = joined
	if len(dead) == 0 {
		return
	}
	p.logger.Warn("pool: PIN_MODEL keys match no live account (inert — refusing to retarget)",
		"account_keys", dead,
		"hint", "remove the entry or correct the key; it will never fall through to another account")
}

// pinnedOut reports whether tok at roster position idx must not serve model:
// the account carries a pin entry naming a different model (comparing both
// the requested id and its registry canonical form). Resolution is
// account-stable (pinForToken): a quarantine reindex moves the entry but the
// pin follows the account, never the slot. A nil registry (or nil config)
// disables matching to exact strings; a nil/empty pin map never pins
// anything out.
func (p *Pool) pinnedOut(cfg *config.Config, tok *tokenEntry, idx int, model string) bool {
	if cfg == nil || len(cfg.PinModel) == 0 {
		return false
	}
	return pinnedOutModel(p.pinForToken(tok, idx, cfg.PinModel), model, p.reg)
}

// pinnedOutModel is the pure pin-vs-model comparison behind pinnedOut:
// "" (unpinned) serves any model; otherwise the requested id must equal the
// pin or its registry canonical form.
func pinnedOutModel(pin, model string, reg *registry.Registry) bool {
	if pin == "" {
		return false
	}
	if model == pin {
		return false
	}
	if reg != nil && reg.ResolveModel(model) == reg.ResolveModel(pin) {
		return false
	}
	return true
}

// allPinnedOut reports whether every live slot is pinned away from model
// (each slot carries a pin entry and none names the model). Callers fail fast
// with pinFailFastError instead of burning quota on doomed admissions.
// Dead pins (stable keys with no live account) cover no slot, so they can
// never manufacture — or escape — this verdict.
func (p *Pool) allPinnedOut(toks *[]*tokenEntry, cfg *config.Config, model string) bool {
	if toks == nil || len(*toks) == 0 || cfg == nil || len(cfg.PinModel) == 0 {
		return false
	}
	for idx, tok := range *toks {
		if !pinnedOutModel(p.pinForToken(tok, idx, cfg.PinModel), model, p.reg) {
			return false
		}
	}
	return true
}

// ResolvePinTarget maps one PIN_MODEL key to its CURRENT roster index and
// stable account key. Legacy numeric keys resolve positionally against the
// live order; stable keys match account_id first, email second. Unknown keys
// and out-of-range slots return an error — fail closed, never entry 0 — so a
// dead account's pin can neither route nor be mistaken for the first slot.
func (p *Pool) ResolvePinTarget(key string) (idx int, stableKey string, err error) {
	toks := p.roster.Load()
	if toks == nil || len(*toks) == 0 {
		return -1, "", fmt.Errorf("pool: PIN_MODEL key %q has no live pool to resolve against", key)
	}
	if config.IsLegacyPinKey(key) {
		n, _ := strconv.Atoi(key)
		if n < 0 || n >= len(*toks) {
			return -1, "", fmt.Errorf("pool: PIN_MODEL slot %q out of range (only %d live slot(s))", key, len(*toks))
		}
		return n, pinAccountKey((*toks)[n]), nil
	}
	for i, tok := range *toks {
		if tok == nil {
			continue
		}
		if id := tok.AccountID(); id != "" && id == key {
			return i, id, nil
		}
	}
	for i, tok := range *toks {
		if tok == nil {
			continue
		}
		if email := tok.Email(); email != "" && email == key {
			return i, email, nil
		}
	}
	return -1, "", fmt.Errorf("pool: PIN_MODEL key %q matches no live account (refusing — it will stay inert, never retargeted)", key)
}

// RewritePinValue translates the legacy numeric entries of a PIN_MODEL value
// to stable account keys wherever the current roster resolves them (write-
// time migration: the settings POST persists the stable form). Entries that
// do not resolve (out-of-range slots, slots with unknown identity yet) are
// kept verbatim for the read-time migration; stable entries pass through
// untouched. Malformed input returns an error and no rewrite.
func (p *Pool) RewritePinValue(raw string) (rewritten string, translated []string, err error) {
	pins, err := config.ParsePinModel(raw)
	if err != nil {
		return "", nil, err
	}
	if len(pins) == 0 {
		return "", nil, nil
	}
	out := make(map[string]string, len(pins))
	for key, model := range pins {
		if !config.IsLegacyPinKey(key) {
			out[key] = model
			continue
		}
		idx, stable, rerr := p.ResolvePinTarget(key)
		if rerr != nil || stable == "" {
			out[key] = model
			continue
		}
		_ = idx
		if _, clash := out[stable]; clash {
			// Both the legacy slot and the stable key pin the same
			// account: the stable entry wins, the legacy one drops.
			continue
		}
		out[stable] = model
		translated = append(translated, key+"->"+stable)
	}
	sort.Strings(translated)
	return config.FormatPinModel(out), translated, nil
}

// pinFailFastError is the client-facing error when no pool account is
// pinned to the requested model. It names the model and states that no
// upstream admission was attempted, so operators recognize a routing
// misconfiguration instead of an upstream outage.
func pinFailFastError(model string, slots int) error {
	return fmt.Errorf("pool: no account pinned to model %q (all %d pool slot(s) pinned to other models); no upstream admission attempted — adjust PIN_MODEL", model, slots)
}

// allLockedOut reports whether every pool slot is administratively locked.
// Callers fail fast with lockedFailFastError instead of the generic
// combined error, which would otherwise read as an upstream outage while no
// upstream admission was ever attempted.
func allLockedOut(toks *[]*tokenEntry) bool {
	if toks == nil || len(*toks) == 0 {
		return false
	}
	for _, tok := range *toks {
		if tok == nil || !tok.locked.Load() {
			return false
		}
	}
	return true
}

// lockedFailFastError is the client-facing error when no pool account can
// serve because every slot is administratively locked. It names the lock
// and states that no upstream admission was attempted, so operators
// recognize an operator lock instead of an upstream outage.
func lockedFailFastError(slots int) error {
	return fmt.Errorf("pool: all %d pool account(s) administratively locked; no upstream admission attempted — unlock a token", slots)
}
