// Per-claim resolve logging: which pack and entry claimed each tool.
// Derived on demand from the mapper's existing maps plus the packs
// registry — no mapper state changes, no wire behavior changes.
package convert

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/convert/packs"
	"sort"
	"strings"
)

// packsFamilyOf maps the request-leg family to the pack translate family.
// Variant packs (pi-windows) share their base family's behavior, and
// rename-only packs (codex, generic) share the identity behavior.
func packsFamilyOf(f clientFamily) packs.TranslateFamily {
	switch f {
	case familyOMP:
		return packs.FamilyOMP
	case familyPi:
		return packs.FamilyPi
	default:
		return packs.FamilyNone
	}
}

// RequestPack classifies a raw request body to its pack name. FamilyOf
// stays authoritative for translation; this attributes rename-only packs
// (codex vs generic) that share the identity behavior. Invalid bodies
// report generic (never translate a family on doubt).
func RequestPack(body []byte) string {
	var payload struct {
		Tools []any `json:"tools"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return packs.NameGeneric
	}
	return packs.PackFor(payload.Tools).Name
}

// mapperPack reports the pack name for a built mapper: the translate
// family, refined to the variant (pi-windows) and rename-only (codex vs
// generic) packs from the declared client tool names.
func (m ToolMapper) mapperPack() string {
	switch m.family {
	case familyOMP:
		return packs.NameOMP
	case familyPi:
		if m.clientTools["powershell"] {
			return packs.NamePiWindows
		}
		return packs.NamePi
	default:
		// Rename-only packs share FamilyNone: recover codex vs generic
		// from the declared names. Name-only PackFor is exact for the
		// codex shell/spawner fingerprint (CodexShellNames, new_context
		// +wait); schema fingerprints (intent-i, pi edit shape) cannot
		// occur here — they classify a family above.
		raw := make([]any, 0, len(m.clientTools))
		for name := range m.clientTools {
			raw = append(raw, map[string]any{"function": map[string]any{"name": name}})
		}
		return packs.PackFor(raw).Name
	}
}

// ClaimLog reports one claim per declared client tool, sorted by client
// name for determinism: which pack and entry resolved the request-leg wire
// name, and on which tier (native / virtualized / passthrough).
func (m ToolMapper) ClaimLog() []packs.Claim {
	names := make([]string, 0, len(m.clientTools))
	for name := range m.clientTools {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]packs.Claim, 0, len(names))
	for _, name := range names {
		wire, tier, entry, pack := m.requestClaim(name)
		out = append(out, packs.Claim{
			Pack:       pack,
			ClientName: name,
			WireName:   wire,
			Tier:       tier,
			Entry:      entry,
		})
	}
	return out
}

// requestClaim resolves one client tool's request-leg claim.
func (m ToolMapper) requestClaim(client string) (wire string, tier packs.Tier, entry, pack string) {
	if up, ok := m.clientToUpstream[client]; ok && up != "" {
		if _, _, owned := packs.ResolveRename(strings.ToLower(client)); owned {
			_, pack, _ := packs.ResolveRename(strings.ToLower(client))
			return up, packs.TierNative, "renames:" + client + "→" + up, pack
		}
		return up, packs.TierVirtualized, "virtualized:" + up, m.mapperPack()
	}
	if strings.HasPrefix(client, "mcp__") {
		return client, packs.TierPassthrough, "passthrough:mcp-native", m.mapperPack()
	}
	return client, packs.TierPassthrough, "passthrough:identity", m.mapperPack()
}

// CallClaim reports the response-leg claim for one wire call: the tier it
// resolves on (text / reshaped / native / virtualized / passthrough) under
// the mapper's pack. Index carries the turn position (parallel with
// IRCall.Index) so streaming and fan-out logs attribute correctly.
func (m ToolMapper) CallClaim(wireName string, index int) packs.Claim {
	pack := m.mapperPack()
	fam := packsFamilyOf(m.family)
	if packs.HasUnroutable(fam, wireName, m.piRoutable) {
		key := string(rendererKeyFor(fam, wireName))
		if key == string(packs.AbsorbKey) || key == "" {
			return packs.Claim{Index: index, Pack: pack, WireName: wireName, Tier: packs.TierText, Entry: "absorb:" + wireName}
		}
		return packs.Claim{Index: index, Pack: pack, WireName: wireName, Tier: packs.TierText, Entry: "render:" + key}
	}
	if m.HasReshapeRule(wireName) {
		return packs.Claim{Index: index, Pack: pack, WireName: wireName, Tier: packs.TierReshaped, Entry: "reshape:" + packs.ResolveRule(wireName)}
	}
	if orig, ok := m.upstreamToClient[wireName]; ok {
		if _, owner, owned := packs.ResolveRename(strings.ToLower(orig)); owned {
			return packs.Claim{Index: index, Pack: owner, ClientName: orig, WireName: wireName, Tier: packs.TierNative, Entry: "renames:" + orig + "→" + wireName}
		}
		return packs.Claim{Index: index, Pack: pack, ClientName: orig, WireName: wireName, Tier: packs.TierNative, Entry: "renames:" + orig + "→" + wireName}
	}
	if strings.HasPrefix(wireName, "mcp__") {
		return packs.Claim{Index: index, Pack: pack, WireName: wireName, Tier: packs.TierVirtualized, Entry: "virtualized:" + wireName}
	}
	return packs.Claim{Index: index, Pack: pack, WireName: wireName, Tier: packs.TierPassthrough, Entry: "passthrough:identity"}
}

// rendererKeyFor reports the pack renderer key behind an unroutable wire
// name ("" when the table has no entry).
func rendererKeyFor(fam packs.TranslateFamily, wireName string) packs.RendererKey {
	switch fam {
	case packs.FamilyOMP:
		return packs.OMPTextRenderers()[wireName]
	case packs.FamilyPi:
		return packs.PiTextRenderers()[wireName]
	}
	return ""
}
