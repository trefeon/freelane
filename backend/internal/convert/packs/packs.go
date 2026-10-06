// Package packs owns the universal tool-translation layer's per-harness
// packs: flat, declarative, fingerprint-detected.
//
// Each pack is a manifest (family, detect fingerprint, capabilities) plus a
// rename map, reshape table (total functions), fallback table, and
// reminder/examples. Detection stays fingerprint-based (schema markers,
// signature names) — packs declare the fingerprints, the core matches them
// in pack-priority order (see PackFor). The translate behavior (request
// renames, response reshape, unroutable text render) is unchanged from the
// pre-pack core switches; the core now delegates to these tables.
//
// Onboarding a new harness = one pack (manifest + rows) + corpus rows +
// one matrix case. pi-windows is the trivial demonstration: a split of pi's
// Windows shell variant that behaves identically to pi and differs only in
// detect fingerprint, rename subset, and reminder text.
//
// This package is self-contained (stdlib only): it must never import the
// parent convert package (import cycle). Small arg helpers are duplicated
// here deliberately so the rule closures have a single source of truth.
package packs

// TranslateFamily is the response-leg behavior a pack selects. It is
// intentionally coarser than the pack set: variant packs (pi-windows) share
// their base family's behavior, and rename-only packs (codex, generic) share
// the identity behavior.
type TranslateFamily int

const (
	// FamilyNone performs no response-leg translation: names restore, args
	// stream byte-identical.
	FamilyNone TranslateFamily = iota
	// FamilyOMP is the floor-only family: CLI-shaped args reshape to OMP
	// shapes and unroutable calls render as text.
	FamilyOMP
	// FamilyPi keeps pi core shapes: pi arg reshape plus unroutable text
	// render for names pi cannot dispatch.
	FamilyPi
)

// Tier classifies how one tool call reaches the client: the capability
// ladder native map → reshaped → text render. Virtualized/passthrough cover
// names no pack entry claims. Unresolvable calls degrade down the ladder and
// never hard-fail the turn.
type Tier int

const (
	// TierPassthrough reached the wire under the client's own name.
	TierPassthrough Tier = iota
	// TierNative rode the pack rename map to an official wire name.
	TierNative
	// TierReshaped rode the rename map and reshaped args on the way back.
	TierReshaped
	// TierText never relayed: the payload rendered as assistant text (or
	// was absorbed when it carried nothing user-facing).
	TierText
	// TierVirtualized could not use its own name on the wire and rode the
	// mcp__ namespace instead.
	TierVirtualized
)

// String reports the tier name for resolve logging.
func (t Tier) String() string {
	switch t {
	case TierNative:
		return "native"
	case TierReshaped:
		return "reshaped"
	case TierText:
		return "text"
	case TierVirtualized:
		return "virtualized"
	default:
		return "passthrough"
	}
}

// Claim records which pack and entry resolved one tool call: the per-claim
// resolve log. Index carries the turn position (parallel with IRCall.Index)
// so streaming and fan-out logs attribute correctly.
type Claim struct {
	Index      int
	Pack       string
	ClientName string
	WireName   string
	Tier       Tier
	Entry      string
}

// Capabilities declares which translation tiers a pack supports. Unresolved
// tiers degrade (reshape falls back to verbatim args, unroutable calls
// render as text or absorb); a pack never hard-fails the turn.
type Capabilities struct {
	// FloorOnly replaces the client tool defs with the canonical wire defs
	// on the request leg (the upstream gate requirement).
	FloorOnly bool
	// ReshapeArgs rewrites wire-shaped args back to client shapes.
	ReshapeArgs bool
	// TextFallback renders unroutable calls as assistant text instead of
	// relaying a name the client cannot dispatch.
	TextFallback bool
}

// Pack is one harness family's declarative translation bundle.
type Pack struct {
	// Name is the frozen pack key: omp, pi, pi-windows, codex, generic.
	Name string
	// Family is the translate behavior this pack selects.
	Family TranslateFamily
	// Caps declares the tiers this pack supports.
	Caps Capabilities
	// Summary is one line on what the pack covers.
	Summary string
	// Reminder is the harness reminder: what the model/operator must hold
	// true while on this pack's wire.
	Reminder string
	// Examples are translation rows in "client → wire → client" prose.
	Examples []string
	// Renames maps lowercase client tool names to official wire names.
	Renames map[string]string
	// ReshapeWires gates which wire names reshape for this pack's family.
	// nil = unrestricted (every rule applies: omp); a set gates by
	// membership (pi core subset, shared by pi-windows); empty = none
	// (rename-only packs).
	ReshapeWires map[string]bool
	// FallbackRoutes maps wire names the family never declares to the
	// client equivalent that dispatches them (floor families only).
	FallbackRoutes map[string]string
	// TextRenderers maps unroutable wire names to their renderer key
	// (AbsorbKey absorbs: nothing user-facing in the payload).
	TextRenderers map[string]RendererKey
	// DetectNote documents the fingerprint PackFor matches on.
	DetectNote string
}

// Pack name constants: the frozen set. TestRemake's JSON contract pins these.
const (
	NameOMP       = "omp"
	NamePi        = "pi"
	NamePiWindows = "pi-windows"
	NameCodex     = "codex"
	NameGeneric   = "generic"
)

// all is the pack registry in match priority order: narrow fingerprints
// first, the generic catch-all last. omp precedes pi because an
// OMP session stripped to pi-vocabulary names would otherwise read as pi
// and restore the wrong arg shapes; pi-windows precedes pi because it is
// the narrower subset; codex precedes generic because generic matches
// everything.
var all []Pack

func buildRegistry() []Pack {
	return []Pack{
		ompPack(),
		piWindowsPack(),
		piPack(),
		codexPack(),
		genericPack(),
	}
}

// All returns the pack registry in match priority order.
func All() []Pack {
	if all == nil {
		all = buildRegistry()
	}
	out := make([]Pack, len(all))
	copy(out, all)
	return out
}

// ByName returns the pack with the given frozen name.
func ByName(name string) (Pack, bool) {
	for _, p := range All() {
		if p.Name == name {
			return p, true
		}
	}
	return Pack{}, false
}

// PackFor matches raw client tools (OpenAI tools[] entries) against the
// pack fingerprints in priority order and returns the claiming pack. The
// generic pack always matches, so this never reports absence.
func PackFor(tools []any) Pack {
	if DetectOMP(tools) {
		p, _ := ByName(NameOMP)
		return p
	}
	if DetectPiWindows(tools) {
		p, _ := ByName(NamePiWindows)
		return p
	}
	if DetectPi(tools) {
		p, _ := ByName(NamePi)
		return p
	}
	if DetectCodex(tools) {
		p, _ := ByName(NameCodex)
		return p
	}
	p, _ := ByName(NameGeneric)
	return p
}

// OwningPack returns the first pack (priority order) whose rename map
// claims the lowercase client name, plus the wire target.
func OwningPack(clientLower string) (packName, wire string, ok bool) {
	for _, p := range All() {
		if w, hit := p.Renames[clientLower]; hit && w != "" {
			return p.Name, w, true
		}
	}
	return "", "", false
}

// renameUnion is the memoized union of every pack rename map: first claim
// wins. Shared rows (find→glob, declared by both omp and pi) carry
// identical targets, so priority order never changes the wire.
var renameUnion map[string]string

// RenameUnion returns the union rename map the request leg resolves
// against. It is exactly the pre-pack clientToOfficial table, partitioned
// across packs: same keys, same targets.
func RenameUnion() map[string]string {
	if renameUnion != nil {
		return renameUnion
	}
	renameUnion = map[string]string{}
	for _, p := range All() {
		for client, wire := range p.Renames {
			if _, taken := renameUnion[client]; !taken {
				renameUnion[client] = wire
			}
		}
	}
	return renameUnion
}

// ResolveRename maps one lowercase client name to its wire name through
// the union table, reporting the owning pack for the claim log.
func ResolveRename(clientLower string) (wire, packName string, ok bool) {
	for _, p := range All() {
		if w, hit := p.Renames[clientLower]; hit && w != "" {
			return w, p.Name, true
		}
	}
	return "", "", false
}
