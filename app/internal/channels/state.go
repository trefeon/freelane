// Ported from the dsh-our-free-model channel pack (MIT © 2026 Jet, gitee.com/iJetLi/deepseek-harness-codearts) — vendored in dsh-our-free-model.
//
// State is the persisted pool document in memory: accounts, the model
// blacklist and the display order. The mutators here are the reference's
// pool/RPC operations (account-pool.ts, channel-pack-rpc.ts:3772) expressed as
// pure functions so they stay testable and composable inside Store.Update.

package channels

import (
	"errors"
	"fmt"
)

// State is the in-memory shape of the persisted pool document.
type State struct {
	// Accounts is the account index, in the user's manual priority order:
	// selection takes the first eligible row, so this order is meaningful, not
	// cosmetic.
	Accounts []Account
	// DisabledModels is the model blacklist: provider id → model id → true.
	// Blacklist semantics: a model is hidden only when its key is present and
	// true; models never recorded are visible (channel-pack-store.ts:50-52).
	DisabledModels map[string]map[string]bool
	// ProviderOrder is the user's custom display order for vendors. Purely
	// presentational: the reference's providerOrder (channel-pack-store.ts:103)
	// is a reversible preference and nothing reads it for routing.
	ProviderOrder []string
}

// ErrEmptyCatalog refuses to disable a provider whose model catalog is empty.
var ErrEmptyCatalog = errors.New("channels: provider has no models to close")

// SetProviderEnabled applies the reference's provider-level toggle
// (channel-pack-rpc.ts:3772-3830) to one state.
//
// Disable requires a non-empty catalog: closing a provider means closing every
// model *and* disabling every account, and the reference refused the operation
// rather than merely disabling accounts — a provider whose models stayed
// visible while all accounts were off would be a worse state than either
// outcome. The catalog is merged into the existing blacklist, so models closed
// individually earlier stay closed.
//
// Enable clears the whole blacklist entry — deliberately ignoring the current
// catalog, so historical dead keys are cleared too (clearDisabledModels,
// account-pool.ts:517-530) — and re-enables the accounts.
//
// Both mutations happen in one pass over one state, so a caller persisting
// through Store.Update gets them atomically.
func SetProviderEnabled(st *State, provider string, enabled bool, catalogModelIDs []string) error {
	if provider == "" {
		return errors.New("channels: provider is empty")
	}
	if enabled {
		delete(st.DisabledModels, provider)
		setAccountsEnabled(st, provider, true)
		return nil
	}
	ids := make([]string, 0, len(catalogModelIDs))
	for _, id := range catalogModelIDs {
		if id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return fmt.Errorf("%w: %s", ErrEmptyCatalog, provider)
	}
	if st.DisabledModels == nil {
		st.DisabledModels = map[string]map[string]bool{}
	}
	blacklist := st.DisabledModels[provider]
	if blacklist == nil {
		blacklist = map[string]bool{}
		st.DisabledModels[provider] = blacklist
	}
	for _, id := range ids {
		blacklist[id] = true
	}
	setAccountsEnabled(st, provider, false)
	return nil
}

// SetModelDisabled opens or closes one model, mirroring setModelDisabled
// (account-pool.ts:378-390): closing writes true, opening deletes the key
// instead of writing false — so the blacklist only ever holds genuinely
// closed models and the configuration file does not accumulate noise. When the
// last closed model of a provider is opened, the provider's entry is removed
// as well.
func SetModelDisabled(st *State, provider, modelID string, disabled bool) error {
	if provider == "" || modelID == "" {
		return errors.New("channels: provider and model id are required")
	}
	if disabled {
		if st.DisabledModels == nil {
			st.DisabledModels = map[string]map[string]bool{}
		}
		blacklist := st.DisabledModels[provider]
		if blacklist == nil {
			blacklist = map[string]bool{}
			st.DisabledModels[provider] = blacklist
		}
		blacklist[modelID] = true
		return nil
	}
	blacklist := st.DisabledModels[provider]
	if blacklist == nil {
		return nil
	}
	delete(blacklist, modelID)
	if len(blacklist) == 0 {
		delete(st.DisabledModels, provider)
	}
	return nil
}

// SetModelRateLimit records the instant a per-model rate limit resets on one
// account, under the reference's only-later-wins rule (updateModelRateLimit,
// account-pool.ts:1066-1103): an existing mark at least as late as the
// incoming one is kept, so a short fallback parsed from a mangled 429 can
// never shorten a mark written from a real reset timestamp — the reference's
// cline "the countdown ended, still limited, shows 60 minutes again" loop.
//
// Nothing changes when the going mark wins or the account is unknown (the
// account may have been removed while a request was in flight; the reference
// logged and moved on — bookkeeping must not fail a request). Returns whether
// the state changed.
func SetModelRateLimit(st *State, accountID, modelID string, resetAtMs int64) bool {
	for i := range st.Accounts {
		a := &st.Accounts[i]
		if a.ID != accountID {
			continue
		}
		if current, known := a.ModelRateLimits[modelID]; known && current >= resetAtMs {
			return false
		}
		if a.ModelRateLimits == nil {
			a.ModelRateLimits = map[string]int64{}
		}
		a.ModelRateLimits[modelID] = resetAtMs
		return true
	}
	return false
}

// SelectAccounts returns the eligible accounts for one request, in state
// order, mirroring the reference's getAvailableAccount candidate filter
// (account-pool.ts:987-1007): same provider, enabled, and not currently
// rate-limited for modelID. The order is the user's manual priority — the
// reference explicitly dropped the early "reset expires soonest" re-sort
// because it made manual ordering a no-op (:998-1007).
//
// An empty modelID skips the rate-limit filter (the caller does not know the
// target model yet); enabled still applies, exactly as in the reference.
//
// limit is the rotation budget expressed as the maximum number of accounts to
// return: at most limit accounts, or every candidate when limit <= 0 (a caller
// honoring RotationUntilExhausted passes a non-positive limit). A caller
// honoring a descriptor's RotationLimit — which counts *switches* — passes
// RotationLimit+1, the first account plus that many retries.
//
// The returned rows are copies, but their ModelRateLimits maps are shared with
// the state — treat them as read-only.
func SelectAccounts(st State, provider, modelID string, limit int, now int64) []Account {
	out := []Account{}
	for _, a := range st.Accounts {
		if a.Provider != provider || !a.Enabled || !a.Available(modelID, now) {
			continue
		}
		out = append(out, a)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out
}

// setAccountsEnabled flips the enabled flag of every account of one provider.
// Accounts live in one global list, so the filter is what keeps one provider's
// toggle from touching another's rows (setAccountsEnabled,
// account-pool.ts:481-513).
func setAccountsEnabled(st *State, provider string, enabled bool) {
	for i := range st.Accounts {
		if st.Accounts[i].Provider == provider {
			st.Accounts[i].Enabled = enabled
		}
	}
}
