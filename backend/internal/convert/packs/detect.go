// Detection fingerprints: packs declare, the core matches. Moved verbatim
// from tools_floor.go (isOMPToolset, isPiToolset, hasPiEditFingerprint)
// plus the two new-pack fingerprints (pi-windows, codex). Match priority
// lives in PackFor (packs.go): omp, pi-windows, pi, codex, generic.
package packs

// OMPSignatureNames are tool names unique to the OMP family across the
// client corpus (verified: codex declares new_context+wait, pi declares
// find, Reasonix/kilocode declare task — none declare these). Two or more
// in one request identifies the family even when intent injection is off
// (PI_NO_INTENT).
var OMPSignatureNames = map[string]bool{
	"eval":          true,
	"learn":         true,
	"manage_skill":  true,
	"context_notes": true,
}

// PiToolVocabulary is pi's complete built-in model-facing vocabulary
// (reference/harnesses/pi packages/coding-agent/src/core/tools/index.ts
// ToolName union; powershell is registered on Windows in place of bash).
// A request whose every declared tool name is in this set is pi or a
// pi-shaped client: across the 21-harness corpus only pi's own sets are
// subsets (opencode/Claude Code share some names but add glob/todowrite/
// PascalCase tools, so they never match). Reports from pi with extension/
// custom tools are not detected — extension schemas may themselves be
// foreign, and the family heuristic deliberately stays conservative.
var PiToolVocabulary = map[string]bool{
	"read":       true,
	"bash":       true,
	"powershell": true,
	"edit":       true,
	"write":      true,
	"grep":       true,
	"find":       true,
	"ls":         true,
}

// CodexShellNames are shell-tool names only the codex harness declares
// across the corpus (corpus-verified: goose/kimi declare bare "shell" but
// never these; the shell→run_terminal_command rename rows live in the
// codex pack). Any one of them fingerprints a codex toolset.
var CodexShellNames = map[string]bool{
	"shell_command":  true,
	"local_shell":    true,
	"container_exec": true,
	"exec_command":   true,
}

// toolName extracts the function name from one raw OpenAI tools[] entry.
func toolName(t any) string {
	m, ok := t.(map[string]any)
	if !ok {
		return ""
	}
	fn, ok := m["function"].(map[string]any)
	if !ok {
		return ""
	}
	name, _ := fn["name"].(string)
	return name
}

// DetectOMP reports whether raw client tools come from the OMP family:
// any parameters.properties carrying the injected `i` intent field, a tool
// named exactly `advise`, or two or more OMP-signature names.
func DetectOMP(tools []any) bool {
	sig := 0
	seen := map[string]bool{}
	for _, t := range tools {
		m, ok := t.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := m["function"].(map[string]any)
		if !ok {
			continue
		}
		if params, ok := fn["parameters"].(map[string]any); ok {
			if props, ok := params["properties"].(map[string]any); ok {
				if _, ok := props["i"]; ok {
					return true
				}
			}
		}
		name, _ := fn["name"].(string)
		// ADVISOR role (omp 18.4.3): advise+read+grep+glob with
		// intentTracing:false — no `i` is injected and no other signature
		// name appears. `advise` is OMP-unique (absent from
		// BUILTIN/HIDDEN_TOOL_NAMES and every other harness in the corpus),
		// so the name alone identifies the family.
		if name == "advise" {
			return true
		}
		if name != "" && OMPSignatureNames[name] && !seen[name] {
			seen[name] = true
			sig++
			if sig >= 2 {
				return true
			}
		}
	}
	return false
}

// DetectPiSubset reports whether every raw client tool name is pi
// vocabulary (pi's default session declares exactly read/bash/edit/write;
// read-only sessions declare read/grep/find/ls). At least two names are
// required: a single generic tool (`read`, `edit`) is every client's name
// and carries no family signal.
func DetectPiSubset(tools []any) bool {
	count := 0
	for _, t := range tools {
		name := toolName(t)
		if name == "" {
			continue
		}
		if !PiToolVocabulary[name] {
			return false
		}
		count++
	}
	return count >= 2
}

// DetectPiFingerprint recognizes pi's batch edit schema — an `edit` tool
// whose parameters carry `edits` as an array of {oldText,newText} objects
// (packages/coding-agent/src/core/tools/edit.ts:34-54, the schema every pi
// session ships). This is the detection path for a pi session carrying
// extension/custom tools (subagent spawners, MCP bridges, …): the extra
// names leave PiToolVocabulary, so the name-subset rule cannot see it, but
// the core edit schema still can. OMP never advertises this shape (its
// replace mode is old_string/new_string, its patch mode op/diff) and no
// other corpus harness declares a batch edits[] edit.
func DetectPiFingerprint(tools []any) bool {
	for _, t := range tools {
		m, ok := t.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := m["function"].(map[string]any)
		if !ok {
			continue
		}
		if name, _ := fn["name"].(string); name != "edit" {
			continue
		}
		params, _ := fn["parameters"].(map[string]any)
		props, _ := params["properties"].(map[string]any)
		edits, _ := props["edits"].(map[string]any)
		items, _ := edits["items"].(map[string]any)
		itemProps, _ := items["properties"].(map[string]any)
		if _, ok := itemProps["oldText"]; !ok {
			continue
		}
		if _, ok := itemProps["newText"]; !ok {
			continue
		}
		return true
	}
	return false
}

// DetectPi reports the pi family: the bare vocabulary subset or the schema
// fingerprint.
func DetectPi(tools []any) bool {
	return DetectPiSubset(tools) || DetectPiFingerprint(tools)
}

// DetectPiWindows reports the pi-windows variant: a pi-vocabulary subset
// that declares powershell (pi's Windows shell registration, in place of
// bash). Default and read-only pi sessions never declare it, so the split
// is exact on the corpus vocabulary. Behavior is identical to pi — only
// the pack name, rename-subset ownership, and reminder differ — which is
// what makes the variant the trivial onboarding demonstration.
func DetectPiWindows(tools []any) bool {
	if !DetectPiSubset(tools) {
		return false
	}
	for _, t := range tools {
		if toolName(t) == "powershell" {
			return true
		}
	}
	return false
}

// DetectCodex fingerprints a codex toolset: any codex-only shell-tool name,
// or the new_context+wait spawner pair (corpus-verified: codex declares
// both; Reasonix declares wait without new_context; OMP sessions carrying
// the pair are claimed by DetectOMP first, which PackFor checks before
// this). Rename-only pack: detection selects capabilities and claim
// attribution, never wire behavior (codex shares the identity behavior
// with generic).
func DetectCodex(tools []any) bool {
	var hasNewContext, hasWait bool
	for _, t := range tools {
		name := toolName(t)
		if name == "" {
			continue
		}
		if CodexShellNames[name] {
			return true
		}
		switch name {
		case "new_context":
			hasNewContext = true
		case "wait":
			hasWait = true
		}
	}
	return hasNewContext && hasWait
}
