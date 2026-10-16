// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Table-driven policy tests: every rung on a thinking-controllable and a
// thinking-uncontrollable model, the floor/capacity/request clamps, the
// Off-omission id list, the menu default, and the patch builder.

package gateway_test

import (
	"reflect"
	"testing"

	"freelane/app/internal/gateway"
)

// ladderFacts is a model on the token ladder that can switch thinking off.
func ladderFacts() gateway.ModelFacts {
	return gateway.ModelFacts{Reasoning: true, CanDisableThinking: true}
}

// alwaysThinkingFacts is the same model when thinking cannot be switched off:
// its whole ladder is doubled.
func alwaysThinkingFacts() gateway.ModelFacts {
	return gateway.ModelFacts{Reasoning: true, CanDisableThinking: false}
}

func TestBudgetForRungs(t *testing.T) {
	tests := []struct {
		name  string
		facts gateway.ModelFacts
		level string
		want  int
	}{
		// Thinking-controllable model: the ported ladder verbatim.
		{"controllable light", ladderFacts(), "light", 2048},
		{"controllable balanced", ladderFacts(), "balanced", 8192},
		{"controllable deep", ladderFacts(), "deep", 32768},

		// Thinking-uncontrollable model: every rung doubled, Deep is capacity.
		{"uncontrollable light", alwaysThinkingFacts(), "light", 4096},
		{"uncontrollable balanced", alwaysThinkingFacts(), "balanced", 16384},
		{"uncontrollable deep", alwaysThinkingFacts(), "deep", 32768},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gateway.BudgetFor(tt.level, tt.facts, nil, nil); got != tt.want {
				t.Errorf("BudgetFor(%q) = %d, want %d", tt.level, got, tt.want)
			}
		})
	}
}

func TestBudgetForClamps(t *testing.T) {
	small := gateway.ModelFacts{Reasoning: true, CanDisableThinking: true, MaxOutput: new(3000)}
	smallAlways := gateway.ModelFacts{Reasoning: true, CanDisableThinking: false, MaxOutput: new(3000)}

	tests := []struct {
		name      string
		facts     gateway.ModelFacts
		requested *int
		fallback  *int
		level     string
		want      int
	}{
		// Deep against a small model capacity: capacity wins over the ladder.
		{"small capacity light", small, nil, nil, "light", 2048},
		{"small capacity balanced", small, nil, nil, "balanced", 3000},
		{"small capacity deep", small, nil, nil, "deep", 3000},

		// A doubled rung above the capacity still clamps to the capacity.
		{"small capacity uncontrollable light", smallAlways, nil, nil, "light", 3000},
		{"small capacity uncontrollable deep", smallAlways, nil, nil, "deep", 3000},

		// Caller max_tokens smaller than the rung lowers every rung to it.
		{"caller below rung light", ladderFacts(), new(1024), nil, "light", 1024},
		{"caller below rung balanced", ladderFacts(), new(1024), nil, "balanced", 1024},
		{"caller below rung deep", ladderFacts(), new(1024), nil, "deep", 1024},

		// Caller max_tokens above the rung cannot raise it.
		{"caller above rung light", ladderFacts(), new(20000), nil, "light", 2048},
		{"caller above rung balanced", ladderFacts(), new(20000), nil, "balanced", 8192},
		{"caller above rung deep", ladderFacts(), new(20000), nil, "deep", 20000},

		// Floor: a tiny caller ceiling is raised to MinBudget, never below.
		{"floor light", ladderFacts(), new(100), nil, "light", 512},
		{"floor balanced", ladderFacts(), new(100), nil, "balanced", 512},
		{"floor deep", ladderFacts(), new(100), nil, "deep", 512},

		// A cleared/zero/negative caller ceiling is *no* ceiling.
		{"cleared caller light", ladderFacts(), new(0), nil, "light", 2048},
		{"cleared caller balanced", ladderFacts(), new(0), nil, "balanced", 8192},
		{"cleared caller deep", ladderFacts(), new(0), nil, "deep", 32768},
		{"negative caller balanced", ladderFacts(), new(-5), nil, "balanced", 8192},

		// The settings fallback clamps the same way, and is ignored when <= 0.
		{"fallback light", ladderFacts(), nil, new(4096), "light", 2048},
		{"fallback balanced", ladderFacts(), nil, new(4096), "balanced", 4096},
		{"fallback deep", ladderFacts(), nil, new(4096), "deep", 4096},
		{"zero fallback deep", ladderFacts(), nil, new(0), "deep", 32768},

		// Clamping order: capacity is the minimum of maxOutput, requested and
		// fallback — the smallest of the three controls.
		{"requested+fallback requested smaller", ladderFacts(), new(1000), new(6000), "balanced", 1000},
		{"requested+fallback fallback smaller", ladderFacts(), new(20000), new(6000), "balanced", 6000},
		{"capacity smaller than requested", small, new(5000), nil, "balanced", 3000},

		// A declared capacity of zero is honoured (then the floor applies).
		{"zero capacity light", gateway.ModelFacts{Reasoning: true, CanDisableThinking: true, MaxOutput: new(0)}, nil, nil, "light", 512},
		{"zero capacity deep", gateway.ModelFacts{Reasoning: true, CanDisableThinking: true, MaxOutput: new(0)}, nil, nil, "deep", 512},

		// Uncontrollable model with a caller ceiling still clamps from the
		// doubled rung.
		{"uncontrollable caller below rung light", alwaysThinkingFacts(), new(4096), nil, "light", 4096},
		{"uncontrollable caller below rung balanced", alwaysThinkingFacts(), new(4096), nil, "balanced", 4096},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gateway.BudgetFor(tt.level, tt.facts, tt.requested, tt.fallback); got != tt.want {
				t.Errorf("BudgetFor(%q, requested=%v, fallback=%v) = %d, want %d",
					tt.level, tt.requested, tt.fallback, got, tt.want)
			}
		})
	}
}

func TestBudgetLadder(t *testing.T) {
	tests := []struct {
		name  string
		facts gateway.ModelFacts
		want  []gateway.LadderRow
	}{
		{
			"controllable",
			ladderFacts(),
			[]gateway.LadderRow{
				{ID: "light", Name: "Light", Tokens: 2048, IsDefault: false},
				{ID: "balanced", Name: "Balanced", Tokens: 8192, IsDefault: true},
				{ID: "deep", Name: "Deep", Tokens: 32768, IsDefault: false},
			},
		},
		{
			"uncontrollable",
			alwaysThinkingFacts(),
			[]gateway.LadderRow{
				{ID: "light", Name: "Light", Tokens: 4096, IsDefault: false},
				{ID: "balanced", Name: "Balanced", Tokens: 16384, IsDefault: true},
				{ID: "deep", Name: "Deep", Tokens: 32768, IsDefault: false},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gateway.BudgetLadder(tt.facts, nil, nil); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BudgetLadder() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSupportsEffortAndResolveLevel(t *testing.T) {
	if gateway.SupportsEffort(ladderFacts()) != true {
		t.Error("SupportsEffort(ladder) = false, want true")
	}
	if gateway.SupportsEffort(gateway.ModelFacts{}) != false {
		t.Error("SupportsEffort(non-reasoning) = true, want false")
	}

	// A model with no effort menu has no rung: a level inherited from elsewhere
	// must not shrink its window.
	if got := gateway.ResolveLevel("light", gateway.ModelFacts{}); got != nil {
		t.Errorf("ResolveLevel on non-reasoning model = %+v, want nil", got)
	}

	// A ladder model falls back to the default rung for an unknown level.
	for _, level := range []string{"light", "balanced", "deep"} {
		if got := gateway.ResolveLevel(level, ladderFacts()); got == nil || got.ID != level {
			t.Errorf("ResolveLevel(%q) = %+v, want id %q", level, got, level)
		}
	}
	for _, level := range []string{"bogus", ""} {
		if got := gateway.ResolveLevel(level, ladderFacts()); got == nil || got.ID != gateway.DefaultLevel {
			t.Errorf("ResolveLevel(%q) = %+v, want default %q", level, got, gateway.DefaultLevel)
		}
	}

	// A menu model records the level the wire carries, defaulting to the menu's
	// own default.
	menu := gateway.ModelFacts{Reasoning: true, Menu: gateway.MenuFor([]string{"reasoning"}, "nvidia/nemotron")}
	if got := gateway.ResolveLevel("high", menu); got == nil || got.ID != "high" {
		t.Errorf("ResolveLevel(high, menu) = %+v, want id high", got)
	}
	if got := gateway.ResolveLevel("bogus", menu); got == nil || got.ID != "high" {
		t.Errorf("ResolveLevel(bogus, menu) = %+v, want menu default high", got)
	}
}

func TestDefaultEffortFor(t *testing.T) {
	if got := gateway.DefaultEffortFor(ladderFacts()); got != gateway.DefaultLevel {
		t.Errorf("DefaultEffortFor(ladder) = %q, want %q", got, gateway.DefaultLevel)
	}
	menu := gateway.ModelFacts{Reasoning: true, Menu: gateway.MenuFor([]string{"reasoning"}, "nvidia/nemotron")}
	if got := gateway.DefaultEffortFor(menu); got != "high" {
		t.Errorf("DefaultEffortFor(menu) = %q, want high", got)
	}
}

func TestMenuFor(t *testing.T) {
	// A row without reasoning support declares no menu at all.
	if got := gateway.MenuFor([]string{"tools", "temperature"}, "vendor/model"); got != nil {
		t.Errorf("MenuFor(no reasoning) = %+v, want nil", got)
	}

	// A reasoning row fully on the menu.
	full := gateway.MenuFor([]string{"reasoning", "tools"}, "nvidia/nemotron-3.5-lightning")
	if full == nil {
		t.Fatal("MenuFor(reasoning row) = nil, want a menu")
	}
	if want := []string{"disabled", "low", "medium", "high"}; !reflect.DeepEqual(full.Levels, want) {
		t.Errorf("MenuFor levels = %v, want %v", full.Levels, want)
	}
	if full.Default != "high" {
		t.Errorf("MenuFor default = %q, want high", full.Default)
	}
	if !full.CanDisable {
		t.Error("MenuFor CanDisable = false, want true")
	}
	if full.OffPatch == nil {
		t.Error("MenuFor OffPatch = nil, want the off patch")
	}
}

// TestMenuForOffOmission pins the id list whose menu omits the off rung: the
// reasoning-mandatory families and the two auto-routers.
func TestMenuForOffOmission(t *testing.T) {
	tests := []struct {
		id          string
		wantDisable bool
	}{
		{"stepfun/step-3", false},
		{"liquid/lfm2-24b", false},
		{"thinkingmachines/inkling-small", false},
		{"kilo-auto/free", false},
		{"openrouter/free", false},
		{"nvidia/nemotron-3.5-lightning", true},
		{"meta/ling-3.0-sante", true},
		{"zai/laguna-s", true},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			m := gateway.MenuFor([]string{"reasoning"}, tt.id)
			if m == nil {
				t.Fatalf("MenuFor(%q) = nil, want a menu", tt.id)
			}
			hasOff := containsLevel(m.Levels, "disabled")
			if hasOff != tt.wantDisable {
				t.Errorf("MenuFor(%q).Levels = %v, off rung present = %v, want %v",
					tt.id, m.Levels, hasOff, tt.wantDisable)
			}
			if m.CanDisable != tt.wantDisable {
				t.Errorf("MenuFor(%q).CanDisable = %v, want %v", tt.id, m.CanDisable, tt.wantDisable)
			}
			if m.OffPatch != nil != tt.wantDisable {
				t.Errorf("MenuFor(%q).OffPatch present = %v, want %v", tt.id, m.OffPatch != nil, tt.wantDisable)
			}
			if m.Default != "high" {
				t.Errorf("MenuFor(%q).Default = %q, want high", tt.id, m.Default)
			}
		})
	}
}

// TestMenuForReturnsClones proves a returned menu cannot corrupt the package
// templates.
func TestMenuForReturnsClones(t *testing.T) {
	m := gateway.MenuFor([]string{"reasoning"}, "nvidia/nemotron")
	m.Patch["reasoning"].(map[string]any)["effort"] = "mutated"
	m.Levels[0] = "mutated"

	again := gateway.MenuFor([]string{"reasoning"}, "nvidia/nemotron")
	if got := again.Patch["reasoning"].(map[string]any)["effort"]; got != "$effort" {
		t.Errorf("template patch changed to %v, want $effort", got)
	}
	if got := again.Levels[0]; got != "disabled" {
		t.Errorf("template levels changed to %v, want disabled first", got)
	}
}

func TestEffortPatchFor(t *testing.T) {
	effort := func(level string) map[string]any {
		return map[string]any{"reasoning": map[string]any{"effort": level}}
	}
	off := map[string]any{"reasoning": map[string]any{"enabled": false}}

	menu := gateway.ModelFacts{Reasoning: true, Menu: gateway.MenuFor([]string{"reasoning"}, "nvidia/nemotron")}
	noOff := gateway.ModelFacts{Reasoning: true, Menu: gateway.MenuFor([]string{"reasoning"}, "kilo-auto/free")}

	tests := []struct {
		name  string
		level string
		facts gateway.ModelFacts
		want  map[string]any
	}{
		{"high", "high", menu, effort("high")},
		{"low", "low", menu, effort("low")},
		{"medium", "medium", menu, effort("medium")},
		{"disabled", "disabled", menu, off},
		{"unknown falls back to default", "bogus", menu, effort("high")},
		// An off rung the menu does not offer falls back to the menu default,
		// never to the off patch.
		{"disabled on no-off model", "disabled", noOff, effort("high")},
		{"high on no-off model", "high", noOff, effort("high")},
		// A model with no declared menu yields no patch.
		{"non-menu model", "high", ladderFacts(), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gateway.EffortPatchFor(tt.level, tt.facts)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("EffortPatchFor(%q) = %#v, want %#v", tt.level, got, tt.want)
			}
		})
	}
}

func containsLevel(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
