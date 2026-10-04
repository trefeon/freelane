package dashboard_test

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/dashboard"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Contract sweep: the canonical PIN_MODEL view (pins/pins_error, Go owns
// the parse) and the single GET defaults source (Go owns the values).
// Red run (pre-track-S tree): dashboard has no CanonicalPins,
// APIConfigDefaults, or pins fields — this file fails to compile.
// Green run: go test ./backend/internal/dashboard/ -run 'TestContractSweep' -count 1
func TestContractSweepCanonicalPins(t *testing.T) {
	cfg := &config.Config{PinModel: map[string]string{
		"hermes@example.com": "deepseek/deepseek-v4-flash",
		"1":                  "z-ai/glm-5.2",
		"acct-01":            "mimo/mimo-v2.5",
	}}
	d := dashboard.New(func() *config.Config { return cfg }, nil, nil, nil, nil)
	pins, pinsErr := d.CanonicalPins()
	if pinsErr != "" {
		t.Fatalf("pinsErr = %q, want empty", pinsErr)
	}
	if len(pins) != 3 {
		t.Fatalf("pins = %v, want 3 entries", pins)
	}
	// Canonical order: legacy slots ascending, then stable keys byte-wise.
	if pins[0].Key != "1" || pins[1].Key != "acct-01" || pins[2].Key != "hermes@example.com" {
		t.Errorf("pins order = %v, want [1 acct-01 hermes@example.com]", pins)
	}
	if pins[0].Model != "z-ai/glm-5.2" || pins[2].Model != "deepseek/deepseek-v4-flash" {
		t.Errorf("pins models = %v, want slot-stable mapping", pins)
	}

	empty := dashboard.New(func() *config.Config { return &config.Config{} }, nil, nil, nil, nil)
	if p, e := empty.CanonicalPins(); len(p) != 0 || e != "" {
		t.Errorf("empty pins = %v/%q, want nil/empty", p, e)
	}
}

func TestContractSweepConfigDefaults(t *testing.T) {
	d := dashboard.New(func() *config.Config { return &config.Config{} }, nil, nil, nil, nil)
	rec := httptest.NewRecorder()
	d.APIConfigDefaults(rec, httptest.NewRequest(http.MethodGet, "/admin/api/config/defaults", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got struct {
		Defaults map[string]string `json:"defaults"`
		Queue    struct {
			QueueWaitSecs    int `json:"queue_wait_secs"`
			QueueDepth       int `json:"queue_depth"`
			SlotsPerAccount  int `json:"slots_per_account"`
			MaxSpillAccounts int `json:"max_spill_accounts"`
			BalanceMinSecs   int `json:"balance_min_secs"`
			BalanceMaxSecs   int `json:"balance_max_secs"`
		} `json:"queue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Defaults["QUEUE_WAIT"] != "30s" || got.Defaults["QUEUE_DEPTH"] != "16" ||
		got.Defaults["SLOTS_PER_ACCOUNT"] != "3" || got.Defaults["MAX_SPILL_ACCOUNTS"] != "0" {
		t.Errorf("queue catalog defaults = %v, want 30s/16/3/0", got.Defaults)
	}
	q := got.Queue
	if q.QueueWaitSecs != 30 || q.QueueDepth != 16 || q.SlotsPerAccount != 3 ||
		q.MaxSpillAccounts != 0 || q.BalanceMinSecs != 5 || q.BalanceMaxSecs != 300 {
		t.Errorf("queue fallbacks = %+v, want 30/16/3/0/5/300", q)
	}
}
