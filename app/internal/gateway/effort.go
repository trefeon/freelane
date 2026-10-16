// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Reasoning-effort policy. This module is pure: it maps an effort level onto a
// generation-token ceiling for one model and turns a menu lane's level into a
// request-body patch. Every per-model fact — whether the model reasons at all,
// its own output capacity, whether thinking can be switched off, and any
// declared effort menu — arrives as an argument, so nothing here knows about a
// specific upstream. The ladder numbers below are the ported defaults; the
// per-model spec-locks (a model's real capacity and thinking behaviour) plug in
// later through ModelFacts.
//
// Why a budget, and not reasoning_effort (README_EN.md): passing an effort
// string upstream was measured to be a no-op on the lane this came from —
// repeated samples at three nominal levels produced statistically
// indistinguishable reasoning tokens. A control that does nothing is worse than
// no control, so a level is a hard output-token ceiling, which does bind. The
// ceiling is shared by thinking and the visible answer, so a model whose
// thinking cannot be switched off pays for deliberation out of the same budget
// and gets its whole ladder doubled — one doubled rung then leaves the answer
// about as much room as it has on a model that can think nothing at all.

package gateway

import "regexp"

// Level is one rung of the token-budget ladder. Ceiling is nil for the top rung
// ("Deep"), which carries no ladder ceiling of its own and inherits the model
// capacity instead.
type Level struct {
	ID      string
	Name    string
	ZH      string
	Ceiling *int
	Hint    string
}

// Levels is the ladder, ordered for display: the slice order is the picker's
// order. The numbers are the ported defaults (Light 2048, Balanced 8192, Deep =
// model capacity); a per-model spec-lock can only lower what goes on the wire,
// never raise it.
var Levels = []Level{
	{ID: "light", Name: "Light", ZH: "精简", Ceiling: new(2048), Hint: "terse deliberation, the fastest answer here."},
	{ID: "balanced", Name: "Balanced", ZH: "均衡", Ceiling: new(8192), Hint: "enough to reason through a normal turn."},
	{ID: "deep", Name: "Deep", ZH: "深思", Ceiling: nil, Hint: "the model's full output capacity, extended deliberation."},
}

const (
	// DefaultLevel is the rung a model with a ladder and no caller choice runs.
	DefaultLevel = "balanced"
	// AlwaysThinkingFactor widens every rung of a model that must think: its
	// deliberation and its visible answer compete for the one ceiling.
	AlwaysThinkingFactor = 2
	// MinBudget is the floor no level is allowed to go below: under it the
	// answer itself cannot land.
	MinBudget = 512
	// DefaultMaxOutput is the capacity assumed for a model that declares none.
	DefaultMaxOutput = 32768
)

// Menu is a model's declared thinking menu — the shape a menu lane carries, in
// which the model's own effort field is the control on the wire rather than the
// token ladder above.
type Menu struct {
	// Levels are the allowed effort ids, in picker order. A nil or empty menu
	// means the model declares no menu and the ladder is the control.
	Levels []string
	// Default is the level the menu treats as its own default.
	Default string
	// Patch is the request-body patch an enabled level turns into; "$effort" is
	// the placeholder the selected level stands in for.
	Patch map[string]any
	// OffPatch is the patch the "disabled" level turns into, when the menu
	// offers it. Absent for a menu whose family keeps thinking on.
	OffPatch map[string]any
	// CanDisable reports whether the menu offers the off rung at all. A menu
	// model bypasses the ladder, so this is informational for the caller that
	// assembles ModelFacts; the doubling applies only to ladder models.
	CanDisable bool
}

// ModelFacts is every per-model input the policy needs. Nothing here is fixed
// to an upstream: the facts arrive from the caller (later, from the model's
// spec-lock).
type ModelFacts struct {
	// Reasoning reports whether the model exposes an effort control at all.
	Reasoning bool
	// MaxOutput is the model's own generation ceiling. Nil means the model
	// declares none and DefaultMaxOutput applies.
	MaxOutput *int
	// CanDisableThinking is false when the model cannot switch thinking off, so
	// every rung of its ladder is doubled.
	CanDisableThinking bool
	// Menu, when non-nil, is a declared thinking menu: the model's own effort
	// field is the control, so the token ladder and its doubling do not apply.
	Menu *Menu
}

// SupportsEffort reports whether a model exposes an effort control at all.
func SupportsEffort(f ModelFacts) bool { return f.Reasoning }

// hasDeclaredMenu reports whether the facts carry a non-empty declared menu.
func hasDeclaredMenu(f ModelFacts) bool {
	return f.Menu != nil && len(f.Menu.Levels) > 0
}

// defaultLevel is the menu's own default id, or its first level when the
// declared default is not among them.
func (m *Menu) defaultLevel() string {
	if m == nil || len(m.Levels) == 0 {
		return ""
	}
	if contains(m.Levels, m.Default) {
		return m.Default
	}
	return m.Levels[0]
}

// ResolveLevel returns the rung in force for one call, resolved the same way
// for the budget sent upstream and the effort recorded against it.
//
// A model with a declared menu records the level the wire actually carries (the
// menu's own choice, not the ladder's nearest rung). A model with no effort menu
// has no rung — its whole output window belongs to the answer, and a level
// inherited from elsewhere must not shrink it. A ladder model the caller did not
// answer with a known level falls back to DefaultLevel.
func ResolveLevel(level string, f ModelFacts) *Level {
	if hasDeclaredMenu(f) {
		chosen := f.Menu.defaultLevel()
		if contains(f.Menu.Levels, level) {
			chosen = level
		}
		return &Level{ID: chosen}
	}
	if !f.Reasoning {
		return nil
	}
	for i := range Levels {
		if Levels[i].ID == level {
			return &Levels[i]
		}
	}
	for i := range Levels {
		if Levels[i].ID == DefaultLevel {
			return &Levels[i]
		}
	}
	return nil
}

// ceilingOf returns the ceiling one rung carries on one model, before capacity
// is applied. It is nil when the rung has no ceiling of its own.
func ceilingOf(entry *Level, f ModelFacts) *int {
	if entry == nil || entry.Ceiling == nil {
		return nil
	}
	if !f.CanDisableThinking {
		return new(*entry.Ceiling * AlwaysThinkingFactor)
	}
	return entry.Ceiling
}

// usableTokens reports a caller-supplied token ceiling, or "none" when it is
// not a positive number. A ceiling that is not a positive number is *no*
// ceiling: the settings page's own cleared input (Number("") || 0) must not
// reach the wire as min(capacity, 0) and clamp every turn to MinBudget.
func usableTokens(v *int) (int, bool) {
	if v == nil || *v <= 0 {
		return 0, false
	}
	return *v, true
}

// BudgetFor resolves the generation ceiling for one level against one model.
//
// The level ceiling is the controlling term; the model's own capacity and the
// session's request can only lower it further, never raise it. The capacity is
// the minimum of the model's max output, the caller's max_tokens and the
// settings fallback. A level with no ceiling inherits the model capacity, which
// is why "Deep" is the top row. A model with a declared menu has its level as
// the real control on the wire, so its ceiling is the capacity regardless of
// level.
func BudgetFor(level string, f ModelFacts, requested, fallback *int) int {
	capacity := DefaultMaxOutput
	if f.MaxOutput != nil {
		capacity = *f.MaxOutput
	}
	if v, ok := usableTokens(requested); ok && v < capacity {
		capacity = v
	}
	if v, ok := usableTokens(fallback); ok && v < capacity {
		capacity = v
	}

	if hasDeclaredMenu(f) {
		return max(MinBudget, capacity)
	}
	ceiling := ceilingOf(ResolveLevel(level, f), f)
	if ceiling == nil {
		return max(MinBudget, capacity)
	}
	return max(MinBudget, min(*ceiling, capacity))
}

// LadderRow is one rung's resolved state for one model right now, for anything
// that has to show the user the number that will actually go out on the wire.
type LadderRow struct {
	ID        string
	Name      string
	Tokens    int
	IsDefault bool
}

// BudgetLadder is the whole ladder as it applies to one model right now.
func BudgetLadder(f ModelFacts, requested, fallback *int) []LadderRow {
	rows := make([]LadderRow, 0, len(Levels))
	for _, entry := range Levels {
		rows = append(rows, LadderRow{
			ID:        entry.ID,
			Name:      entry.Name,
			Tokens:    BudgetFor(entry.ID, f, requested, fallback),
			IsDefault: entry.ID == DefaultLevel,
		})
	}
	return rows
}

// DefaultEffortFor is the effort id the harness should treat as this model's
// default: the menu's own default for a menu model, DefaultLevel otherwise.
func DefaultEffortFor(f ModelFacts) string {
	if hasDeclaredMenu(f) {
		if chosen := f.Menu.defaultLevel(); chosen != "" {
			return chosen
		}
	}
	return DefaultLevel
}

// kiloEffortPatch is the enabled-level patch; kiloEffortOffPatch is the off
// patch. Both are the gateway's unified reasoning-object shape, in which
// "effort" picks a level and "enabled: false" switches thinking off.
var (
	kiloEffortPatch    = map[string]any{"reasoning": map[string]any{"effort": "$effort"}}
	kiloEffortOffPatch = map[string]any{"reasoning": map[string]any{"enabled": false}}
)

// kiloReasoningMandatory and kiloNoDisableIDs are the families whose menus omit
// the off rung rather than promise a rung that fails the turn: the mandatory
// families refuse it outright (HTTP 400), and the two auto-routers accept the
// parameter but keep thinking anyway.
var (
	kiloReasoningMandatory = []*regexp.Regexp{
		regexp.MustCompile(`^stepfun/`),
		regexp.MustCompile(`^liquid/`),
		regexp.MustCompile(`^thinkingmachines/`),
	}
	kiloNoDisableIDs = map[string]bool{"kilo-auto/free": true, "openrouter/free": true}
)

// kiloMenuLevels are the levels the menu offers when thinking can be switched
// off; kiloMenuLevelsNoOff is the same list without the off rung.
var (
	kiloMenuLevels      = []string{"disabled", "low", "medium", "high"}
	kiloMenuLevelsNoOff = []string{"low", "medium", "high"}
)

// MenuFor returns the thinking menu a listing row declares, given the row's
// supported parameters and its id, or nil when the row declares no reasoning
// support at all. A menu exists iff the supported parameters include
// "reasoning". The off rung is omitted for the ids that cannot honour it (the
// reasoning-mandatory families and the two auto-routers); the menu's own
// default is its top level, "high".
func MenuFor(supportedParams []string, id string) *Menu {
	if !contains(supportedParams, "reasoning") {
		return nil
	}
	canDisable := !matchesAny(kiloReasoningMandatory, id) && !kiloNoDisableIDs[id]
	m := &Menu{
		Default: "high",
		Patch:   deepClone(kiloEffortPatch).(map[string]any),
	}
	if canDisable {
		m.Levels = append([]string(nil), kiloMenuLevels...)
		m.OffPatch = deepClone(kiloEffortOffPatch).(map[string]any)
	} else {
		m.Levels = append([]string(nil), kiloMenuLevelsNoOff...)
	}
	m.CanDisable = canDisable
	return m
}

// EffortPatchFor returns the request-body patch a menu lane's level turns into,
// or nil when the model declares no menu. A level the menu does not offer falls
// back to the menu's default.
func EffortPatchFor(level string, f ModelFacts) map[string]any {
	if !hasDeclaredMenu(f) {
		return nil
	}
	chosen := level
	if !contains(f.Menu.Levels, level) {
		chosen = f.Menu.defaultLevel()
	}
	if chosen == "disabled" && f.Menu.OffPatch != nil {
		return instantiatePatch(f.Menu.OffPatch, chosen)
	}
	if f.Menu.Patch == nil {
		return nil
	}
	return instantiatePatch(f.Menu.Patch, chosen)
}

// instantiatePatch deep-clones a declared patch and substitutes the selected
// level for the "$effort" placeholder. A patch with no placeholder is emitted
// as-is (the off patch), so a level whose mapping does not name the level itself
// is expressible.
func instantiatePatch(patch map[string]any, effort string) map[string]any {
	out := make(map[string]any, len(patch))
	for key, value := range patch {
		out[key] = walkEffort(value, effort)
	}
	return out
}

// walkEffort substitutes the placeholder through a JSON-shaped value.
func walkEffort(value any, effort string) any {
	switch v := value.(type) {
	case string:
		if v == "$effort" {
			return effort
		}
		return v
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = walkEffort(v[i], effort)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, inner := range v {
			out[key] = walkEffort(inner, effort)
		}
		return out
	default:
		return value
	}
}

// deepClone returns an independent copy of a JSON-shaped value, so a returned
// menu can never mutate the package template.
func deepClone(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, inner := range v {
			out[key] = deepClone(inner)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = deepClone(v[i])
		}
		return out
	default:
		return value
	}
}

// contains reports whether want is in list.
func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// matchesAny reports whether id matches any of the patterns.
func matchesAny(patterns []*regexp.Regexp, id string) bool {
	for _, p := range patterns {
		if p.MatchString(id) {
			return true
		}
	}
	return false
}
