package lanes

import "strings"

// resolvableEffortTags is the one effort-tag table: the reasoning-effort
// suffixes a client may append to a model id ("(max)", ":high", …) and the
// gateway's resolver strips before any lookup. The lane registry validates
// against the same table (validateModel/strippedSuffix): a lane model id
// carrying one of these is unreachable, because the client sends it, the
// gateway rewrites it, and the lane lookup never sees what was sent.
var resolvableEffortTags = map[string]bool{
	"max": true, "high": true, "medium": true, "low": true,
	"minimal": true, "xhigh": true, "ultra": true,
}

// resolvableContextTags is the context-marker table: Claude Code's
// extended-context suffix, a client-side hint that is not part of the
// upstream model id.
var resolvableContextTags = map[string]bool{"1m": true, "200k": true}

// ResolveModel strips reasoning-effort / context suffixes (e.g. "(max)",
// "(high)", ":max") so the bare upstream id is looked up.
// The gateway NEVER auto-upgrades base models to their -max extended-context
// variants: those are per-account upstream provisions, so a client that
// holds a -max grant requests the id literally.
//
// Relocated here from the retired registry package (registry_resolve.go)
// when the pooled side was excised: the suffix rule is about the CLIENT's
// request (the effort tag a picker appends, Claude Code's context marker),
// not about any pool entitlement, and lanes is the package that must reject
// ids the resolver would rewrite.
func ResolveModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}

	if strings.HasSuffix(model, ")") {
		if idx := strings.LastIndex(model, "("); idx > 0 {
			tag := normalizeTag(model[idx+1 : len(model)-1])
			if resolvableEffortTags[tag] {
				model = strings.TrimSpace(model[:idx])
			}
		}
	} else if idx := strings.LastIndex(model, ":"); idx > 0 {
		tag := normalizeTag(model[idx+1:])
		if resolvableEffortTags[tag] {
			model = strings.TrimSpace(model[:idx])
		}
	}

	// Claude Code's extended-context marker (reference/agents/claude-code):
	// the CLI appends "[1m]" to models it believes support the 1M-context beta
	// and mirrors the capability in anthropic-beta. The marker is a client-side
	// context hint, not part of the upstream model id — strip it so the
	// served-model gate resolves the bare id. Mirrors 9router's
	// stripModelContextMarker (reference/routers/9router).
	if strings.HasSuffix(model, "]") {
		if idx := strings.LastIndex(model, "["); idx > 0 {
			tag := normalizeTag(model[idx+1 : len(model)-1])
			if resolvableContextTags[tag] {
				model = strings.TrimSpace(model[:idx])
			}
		}
	}

	return model
}
