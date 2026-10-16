// Ported from the dsh-our-free-model channel pack (MIT © 2026 Jet, gitee.com/iJetLi/deepseek-harness-codearts) — vendored in dsh-our-free-model.
//
// Account is the persisted account index entry and its JSON codec. The entry
// mirrors ProviderAccountEntry (types.ts:44-101): the credential itself never
// lives here — only the ref it is stored under — so the index and the
// credential store evolve independently.

package channels

import (
	"encoding/json"
)

// Account is one row of the account index, independent of how the credential
// behind CredentialRef is stored.
type Account struct {
	// ID is the account identity: "{provider}-{suffix}" (types.ts:46).
	ID string `json:"id"`
	// Provider is the vendor id this account belongs to; it matches
	// Descriptor.ID (the reference's product.id — its adapters were explicit
	// that it must never be spelled as a literal at call sites).
	Provider string `json:"provider"`
	// Nickname is the user-facing name. The store falls back to ID when a
	// document carries none (channel-pack-store.ts:248).
	Nickname string `json:"nickname"`
	// Enabled gates automatic selection only: a disabled account still counts
	// for display and explicit probes. A row decoded from JSON without the key
	// reads as enabled — the reference's `enabled !== false`
	// (channel-pack-store.ts:246), materialized in UnmarshalJSON.
	Enabled bool `json:"enabled"`
	// CredentialRef is the name the credential is stored under, shape
	// "{PROVIDER}_ACCOUNT_{HEX}" (types.ts:54). An account whose ref cannot be
	// resolved is unusable at request time.
	CredentialRef string `json:"credentialRef"`
	// CreatedAt is the creation instant in milliseconds.
	CreatedAt int64 `json:"createdAt"`
	// ExpiresAt is the credential expiry instant in milliseconds, used for
	// display; 0 = unknown (the reference's optional expiresAt, types.ts:58).
	ExpiresAt int64 `json:"expiresAt,omitempty"`
	// Refreshable reports whether the credential can be renewed silently.
	// Decoded rows without the key read as true (channel-pack-store.ts:247).
	Refreshable bool `json:"refreshable"`
	// ModelRateLimits maps a model id to the instant (ms) its rate limit
	// resets. 0 or absent = not limited (types.ts:36-41 RateLimitInfo; :62
	// modelRateLimits). Marks are only ever extended, never shortened — see
	// SetModelRateLimit.
	ModelRateLimits map[string]int64 `json:"modelRateLimits,omitempty"`
}

// Available reports whether the account may serve modelID at now, mirroring
// the candidate filter of the reference's getAvailableAccount
// (account-pool.ts:990-996): an empty modelID or an unknown, zero or already
// expired mark reads as not rate-limited.
func (a Account) Available(modelID string, now int64) bool {
	if modelID == "" {
		return true
	}
	reset, known := a.ModelRateLimits[modelID]
	if !known || reset == 0 || now >= reset {
		return true
	}
	return false
}

// UnmarshalJSON decodes one account row tolerantly, so a hand-edited or
// foreign state document degrades field-by-field instead of failing whole.
//
// This is where the reference's "defaults true unless exactly false" rule for
// Enabled and Refreshable lives (channel-pack-store.ts:246-247): a Go bool
// cannot distinguish absent from explicit false, so only the literal JSON
// false disables; absent, null, "false" or 0 all read as true. A row that is
// not a JSON object decodes as the zero row, which SanitizeAccounts then
// drops for its empty id.
func (a *Account) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		*a = Account{}
		return nil
	}
	*a = Account{
		ID:              jsonString(raw["id"]),
		Provider:        jsonString(raw["provider"]),
		Nickname:        jsonString(raw["nickname"]),
		Enabled:         jsonBoolUnlessFalse(raw["enabled"]),
		CredentialRef:   jsonString(raw["credentialRef"]),
		CreatedAt:       jsonInt64(raw["createdAt"]),
		ExpiresAt:       jsonInt64(raw["expiresAt"]),
		Refreshable:     jsonBoolUnlessFalse(raw["refreshable"]),
		ModelRateLimits: jsonRateLimits(raw["modelRateLimits"]),
	}
	return nil
}

// jsonString returns the raw value when it is a JSON string, else "".
func jsonString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// jsonBoolUnlessFalse implements the reference's `x !== false` rule: only the
// literal JSON false is a "no"; every other value (absent, null, "false",
// numbers) reads as true.
func jsonBoolUnlessFalse(raw json.RawMessage) bool {
	return string(raw) != "false"
}

// jsonInt64 returns the raw value when it is a JSON number, else 0.
func jsonInt64(raw json.RawMessage) int64 {
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0
	}
	return n
}

// jsonRateLimits decodes the per-model reset map, keeping only numeric
// entries. Dirty values are dropped rather than carried: every read site
// treats a non-number as "no mark" anyway (see Available), and keeping them
// would only fan the dirt out through re-encoding.
func jsonRateLimits(raw json.RawMessage) map[string]int64 {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || len(entries) == 0 {
		return nil
	}
	out := make(map[string]int64, len(entries))
	for modelID, value := range entries {
		var reset int64
		if modelID == "" || json.Unmarshal(value, &reset) != nil {
			continue
		}
		out[modelID] = reset
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SanitizeAccounts normalizes an account list, mirroring the reference's
// sanitizeAccounts (channel-pack-store.ts:235-255): only rows carrying all of
// a non-empty id, provider and credentialRef survive, because anything less
// cannot resolve a credential and would only fail selection repeatedly. A
// missing nickname falls back to the id (:248).
//
// Enabled is not re-derived here: it was already materialized by
// Account.UnmarshalJSON, and a Go bool cannot tell "absent" from "false"
// afterwards. Callers constructing rows programmatically must set Enabled
// (and Refreshable) themselves.
func SanitizeAccounts(in []Account) []Account {
	out := make([]Account, 0, len(in))
	for _, a := range in {
		if a.ID == "" || a.Provider == "" || a.CredentialRef == "" {
			continue
		}
		if a.Nickname == "" {
			a.Nickname = a.ID
		}
		out = append(out, a)
	}
	return out
}
