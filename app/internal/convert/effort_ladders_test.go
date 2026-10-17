// Ported from backend/internal/convert/effort_ladders_test.go (M0 slice 8).

package convert

import (
	"reflect"
	"testing"
)

// The convert-side effort helpers own the ladder facts directly (the retired
// modelcat table was their former source; the pooled side took it with it).
// This test pins the facts against the vendor rows they mirror: exact ids,
// suffixed variants, bare ids, and unknown ids.

func TestEffortHelpersLadderFacts(t *testing.T) {
	mediumless := []string{
		"deepseek/deepseek-v4-flash",
		"deepseek/deepseek-v4-pro",
		"stealth/ox-alpha",
		"z-ai/glm-5.3-flash",
		"ox-alpha",
		"deepseek-v4-flash",
	}
	notMediumless := []string{
		"stealth/ox-alpha-20260812",
		"openai/gpt-5.6-luna",
		"mimo/mimo-v2.5",
		"minimax/minimax-m3",
		"z-ai/glm-5.2",
		"crof/kimi-k3-eco",
		"acme/widget-9000",
		"",
	}
	for _, model := range append(append([]string{}, mediumless...), notMediumless...) {
		want := false
		for _, m := range mediumless {
			if m == model {
				want = true
				break
			}
		}
		if got := isMediumlessLadderModel(model); got != want {
			t.Errorf("isMediumlessLadderModel(%q) = %v, want %v", model, got, want)
		}
	}

	strict := []string{"mimo/mimo-v2.5", "deepseek/deepseek-v4-flash", "crof/kimi-k3-eco"}
	notStrict := []string{"openai/gpt-5.6-luna", "minimax/minimax-m3", "z-ai/glm-5.2", "acme/widget-9000", ""}
	for _, model := range strict {
		if !isStrictReasoningModel(model) {
			t.Errorf("isStrictReasoningModel(%q) = false, want true", model)
		}
	}
	for _, model := range notStrict {
		if isStrictReasoningModel(model) {
			t.Errorf("isStrictReasoningModel(%q) = true, want false", model)
		}
	}
}

func TestEffortsForModelLadders(t *testing.T) {
	cases := []struct {
		model string
		want  []string
	}{
		{"deepseek/deepseek-v4-flash", []string{"low", "high", "max"}},
		{"deepseek/deepseek-v4-pro", []string{"low", "high", "max"}},
		{"stealth/ox-alpha", []string{"low", "high", "max"}},
		{"z-ai/glm-5.3-flash", []string{"low", "high", "max"}},
		{"openai/gpt-5.6-luna", []string{"low", "medium", "high", "xhigh", "max"}},
		{"mimo/mimo-v2.5", []string{"high"}},
		{"minimax/minimax-m3", []string{"high"}},
		{"z-ai/glm-5.2", reasoningLadder[:]},
		{"acme/widget-9000", reasoningLadder[:]},
		{"", reasoningLadder[:]},
	}
	for _, tc := range cases {
		if got := effortsForModel(tc.model); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("effortsForModel(%q) = %v, want %v", tc.model, got, tc.want)
		}
	}
}
