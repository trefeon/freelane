package dashboard

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/config"
	"net/http"
	"sort"
	"strconv"
)

// Contract-sweep additive surface (Track S): backend-hint replacements for
// the frontend ponytail mirrors. All three are pure reads over the live
// snapshot/config — no pool/session/convert/relay behavior change.
//
//  1. GET /admin/api/pool/next-account?model= — the head-of-walk hint that
//     replaces frontend predictNextAccount (which reimplemented
//     spill_order eligibility minus Freebucks caps).
//  2. pins/pins_error on the tokens payloads — the canonical PIN_MODEL
//     view that replaces the frontend parsePinEntries/distinctPinModels
//     mirror (Go owns the parse via config.ParsePinModel).
//  3. GET /admin/api/config/defaults — the single GET config/defaults
//     source (Go owns the values; the frontend deletes its loader-mirror
//     constants).

// NextAccountResponse is the GET /admin/api/pool/next-account answer: the
// head-of-walk lane, or ok=false with no lane (never a guess — the caller
// renders the rule text without a name).
type NextAccountResponse struct {
	OK          bool   `json:"ok"`
	Index       int    `json:"index,omitempty"`
	Email       string `json:"email,omitempty"`
	AccountID   string `json:"account_id,omitempty"`
	Warm        bool   `json:"warm,omitempty"`
	PinnedModel string `json:"pinned_model,omitempty"`
	Model       string `json:"model,omitempty"`
}

// PinEntry is one canonical PIN_MODEL entry: stable account key → model.
type PinEntry struct {
	Key   string `json:"key"`
	Model string `json:"model"`
}

// ConfigDefaultsResponse is the GET /admin/api/config/defaults answer: the
// catalog key → shipped default plus the loader-fallback notes for the
// queue keys the strategy badge classifies with.
type ConfigDefaultsResponse struct {
	Defaults map[string]string `json:"defaults"`
}

// QueueDefaults carries the loader fallbacks for the four strategy knobs,
// mirrored from config.Load (config_load.go): the values the gateway runs
// with when the key is absent or unparseable.
type QueueDefaults struct {
	QueueWaitSecs    int `json:"queue_wait_secs"`
	QueueDepth       int `json:"queue_depth"`
	SlotsPerAccount  int `json:"slots_per_account"`
	MaxSpillAccounts int `json:"max_spill_accounts"`
	BalanceMinSecs   int `json:"balance_min_secs"`
	BalanceMaxSecs   int `json:"balance_max_secs"`
}

// APINextAccount serves the head-of-walk hint for ?model= ("" = any-model:
// unanimous pins resolve, split pins name no lane).
func (d *Dashboard) APINextAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	model := ""
	if r != nil && r.URL != nil {
		model = r.URL.Query().Get("model")
	}
	var pins map[string]string
	if cfg := d.cfg(); cfg != nil {
		pins = cfg.PinModel
	}
	hint, ok := d.pool.NextEligibleForModel(model, pins)
	if !ok {
		_ = json.NewEncoder(w).Encode(NextAccountResponse{OK: false, Model: model})
		return
	}
	_ = json.NewEncoder(w).Encode(NextAccountResponse{
		OK:          true,
		Index:       hint.Index,
		Email:       hint.Email,
		AccountID:   hint.AccountID,
		Warm:        hint.Warm,
		PinnedModel: hint.PinnedModel,
		Model:       model,
	})
}

// CanonicalPins returns the server-parsed PIN_MODEL view: the live map in
// canonical order (legacy slots ascending, then stable keys in byte order
// — the same order config.FormatPinModel serializes). The loader rejects
// malformed values at load, so the live map always parses — pinsErr is the
// forward-compat slot for a future raw literal. Callers that need
// per-account resolution use the tokenCard.pinned_model field
// (pool-resolved, account-stable) instead of re-parsing here.
func (d *Dashboard) CanonicalPins() (pins []PinEntry, pinsErr string) {
	cfg := d.cfg()
	if cfg == nil || len(cfg.PinModel) == 0 {
		return nil, ""
	}
	var nums []int
	var keys []string
	for k := range cfg.PinModel {
		if config.IsLegacyPinKey(k) {
			n, _ := strconv.Atoi(k)
			nums = append(nums, n)
		} else {
			keys = append(keys, k)
		}
	}
	sort.Ints(nums)
	sort.Strings(keys)
	for _, n := range nums {
		k := strconv.Itoa(n)
		pins = append(pins, PinEntry{Key: k, Model: cfg.PinModel[k]})
	}
	for _, k := range keys {
		pins = append(pins, PinEntry{Key: k, Model: cfg.PinModel[k]})
	}
	return pins, ""
}

func (d *Dashboard) APIConfigDefaults(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	defs := map[string]string{}
	for _, def := range config.Catalog() {
		defs[def.Key] = def.Default
	}
	_ = json.NewEncoder(w).Encode(struct {
		ConfigDefaultsResponse
		Queue QueueDefaults `json:"queue"`
	}{
		ConfigDefaultsResponse: ConfigDefaultsResponse{Defaults: defs},
		Queue: QueueDefaults{
			QueueWaitSecs:    30,
			QueueDepth:       16,
			SlotsPerAccount:  3,
			MaxSpillAccounts: 0,
			BalanceMinSecs:   5,
			BalanceMaxSecs:   300,
		},
	})
}
