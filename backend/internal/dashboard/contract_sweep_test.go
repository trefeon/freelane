package dashboard_test

import (
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/dashboard"
	"testing"
)

// Contract sweep: the canonical PIN_MODEL view (pins/pins_error, Go owns
// the parse). The GET /admin/api/config/defaults shape is covered by the
// AdminAPIPaths registry entry (openapi.json emit pins the wire); a second
// value-level test here would re-pin the same defaults.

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
