// Pack manifests: one constructor per family. Tables live in renames.go,
// reshape.go, and fallback.go; these constructors bind them to the frozen
// pack names with capabilities, reminders, and examples.
//
// Capability tiers: native map (Renames) → reshaped (Rules via Fanout) →
// text render (TextRenderers). A pack declares which tiers it supports in
// Caps; anything unresolvable degrades down the ladder and never
// hard-fails the turn.
package packs

// ompPack is the Oh My Pi harness pack: floor-only wire, OMP-shaped arg
// reshape, and unroutable text fallback.
func ompPack() Pack {
	return Pack{
		Name:   NameOMP,
		Family: FamilyOMP,
		Caps:   Capabilities{FloorOnly: true, ReshapeArgs: true, TextFallback: true},
		Summary: "Oh My Pi harness: floor-only wire (16 canonical defs + pins), " +
			"OMP-shaped arg reshape, unroutable text fallback.",
		Reminder: "Floor-only wire: the model sees exactly the 16 canonical CLI " +
			"definitions plus the end_turn/decide pins — dropped client tools " +
			"never reach the model, so their calls never need restoring. " +
			"The model fills CLI-shaped args for the floor tools; the response " +
			"leg reshapes them back and restores names via the fallback routes. " +
			"Calls with no OMP equivalent never relay: they render as assistant " +
			"text (or absorb when there is nothing to show).",
		Examples: []string{
			"read_files {paths:[a,b]} → one read {path} per entry, order preserved",
			"str_replace {replacements:[...]} → one edit {old_string,new_string} per replacement",
			"find rides the wire as glob, restores to find {query, grep_keywords}",
			"suggest_followups renders as a markdown next-steps list, never relays",
		},
		Renames: ompRenames,
		// nil = unrestricted: every rule in Rules applies to this family.
		ReshapeWires:   nil,
		FallbackRoutes: OMPFallbackRoutes(),
		TextRenderers:  OMPTextRenderers(),
		DetectNote: "intent `i` parameters property, `advise` name, or 2+ of " +
			"eval/learn/manage_skill/context_notes (OMP checked first: an " +
			"OMP session stripped to pi-vocabulary names must not read as pi).",
	}
}

// piPack is the pi harness pack (the upstream OMP forked from): the wire
// already carries official names with canonical substituted definitions for
// every pi core tool, so nothing is floored — but responses still reshape
// to pi shapes, and pi-unroutable calls degrade to text instead of
// relaying a name pi's dispatcher answers with "Tool <name> not found".
func piPack() Pack {
	return Pack{
		Name:   NamePi,
		Family: FamilyPi,
		Caps:   Capabilities{FloorOnly: false, ReshapeArgs: true, TextFallback: true},
		Summary: "pi harness: canonical substituted defs on the wire, pi-shaped " +
			"arg reshape, unroutable text fallback.",
		Reminder: "No flooring: every pi core tool maps onto a canonical wire " +
			"def, so the model sees official names. The response leg reshapes " +
			"CLI args back to pi shapes (singular read keeps offset/limit, " +
			"batch-native edit takes all replacements in one call) and only " +
			"for the wire names pi's core toolset maps onto — an extension " +
			"tool under another canonical name keeps its own args. " +
			"Unroutable names render as text unless the client itself declared " +
			"them (routable extensions stay real calls).",
		Examples: []string{
			"read_files {paths:[{path,offset,limit}]} → one read {path,offset,limit} per entry",
			"str_replace {replacements:[...]} → one edit {path,edits:[{oldText,newText}]} call",
			"write_todos renders as a markdown checklist (pi has no todo tool)",
			"a pi extension declaring its own web_search keeps receiving real calls",
		},
		Renames:        piRenames,
		ReshapeWires:   PiReshapeWires,
		FallbackRoutes: nil,
		TextRenderers:  PiTextRenderers(),
		DetectNote: "pi-vocabulary subset (2+ of read/bash/powershell/edit/write/" +
			"grep/find/ls) or the batch-edits edit schema fingerprint " +
			"(edits[] of {oldText,newText}).",
	}
}

// piWindowsPack is the trivial-variant demonstration: a split of pi's
// Windows shell registration that behaves identically to pi and differs
// only in detect fingerprint, rename-subset ownership, and reminder text.
// Onboarding a new harness looks exactly like this constructor plus corpus
// rows plus one matrix case.
func piWindowsPack() Pack {
	return Pack{
		Name:   NamePiWindows,
		Family: FamilyPi,
		Caps:   Capabilities{FloorOnly: false, ReshapeArgs: true, TextFallback: true},
		Summary: "pi on Windows: identical to pi, split out as the variant- " +
			"onboarding demonstration (owns the powershell row).",
		Reminder: "Same wire contract as pi: canonical substituted defs, " +
			"pi-shaped response args, unroutable text fallback. The only " +
			"difference is the shell registration — powershell in place of " +
			"bash — so Windows sessions claim this pack while default and " +
			"read-only sessions stay on pi. All other core rows resolve " +
			"through the shared pi table in the union.",
		Examples: []string{
			"powershell {command,...} rides the wire as run_terminal_command",
			"read/edit/bash reshape exactly as pi (shared fanout)",
			"a session without powershell stays on the pi pack",
		},
		Renames:        piWindowsRenames,
		ReshapeWires:   PiReshapeWires,
		FallbackRoutes: nil,
		TextRenderers:  PiTextRenderers(),
		DetectNote: "pi-vocabulary subset that declares powershell (checked " +
			"before pi: the narrower subset wins).",
	}
}

// codexPack is the codex/OpenAI-harness pack: rename-only. Shell-family
// names ride the official run_terminal_command wire name; parameter schemas
// forward untouched, so arguments come back in client shape and only the
// name restores downstream. No reshape, no fallback, no flooring.
func codexPack() Pack {
	return Pack{
		Name:   NameCodex,
		Family: FamilyNone,
		Caps:   Capabilities{FloorOnly: false, ReshapeArgs: false, TextFallback: false},
		Summary: "codex harness: rename-only (shell vocabulary → " +
			"run_terminal_command), byte-identical arg streaming.",
		Reminder: "Native tier only: mapped shell names translate, everything " +
			"else virtualizes or passes through with schemas untouched. The " +
			"response leg restores names and streams args byte-identical — " +
			"no reshape buffers, no text fallback. Delegation spawner names " +
			"(new_context/wait pairs) never enter wire claims as tools.",
		Examples: []string{
			"exec_command → run_terminal_command, args verbatim both ways",
			"shell/local_shell/container_exec → run_terminal_command",
			"unmapped codex names virtualize to mcp__<name> and restore exactly",
		},
		Renames:        codexRenames,
		ReshapeWires:   map[string]bool{},
		FallbackRoutes: nil,
		TextRenderers:  nil,
		DetectNote: "any codex-only shell name (shell_command/local_shell/" +
			"container_exec/exec_command) or the new_context+wait spawner " +
			"pair (OMP sessions carrying the pair are claimed by omp first).",
	}
}

// genericPack is the catch-all: every other corpus harness plus unknown
// clients. Harness-specific rename rows live here; the CLI-vocabulary rows
// shared with pi core (read/edit/write/bash/grep/ls) resolve through the
// union's pi table. Unknown-but-legal custom names virtualize (policy
// 2026-09-30: the free-tier gate flags toolsets carrying names outside the
// CLI vocabulary); wire-grammar-illegal names are legalized and restored
// downstream — one illegal name fails the whole upstream request, so
// verbatim passthrough is not an option for them.
func genericPack() Pack {
	return Pack{
		Name:   NameGeneric,
		Family: FamilyNone,
		Caps:   Capabilities{FloorOnly: false, ReshapeArgs: false, TextFallback: false},
		Summary: "catch-all: harness-specific renames for every other corpus " +
			"harness, virtualize/legalize for the unknown, byte-identical relay.",
		Reminder: "Native tier for the rename rows, virtualize/legalize tiers " +
			"for the unknown, passthrough for client-native mcp__ names — " +
			"always restoring to the exact client spelling. Schemas forward " +
			"untouched, so no argument translation is ever invented. When " +
			"two client tools resolve to the same wire name, the first keeps " +
			"the official name and later ones virtualize (strict upstreams " +
			"reject duplicate tool names outright).",
		Examples: []string{
			"codebase_search → code_search (Cline/Roo), args verbatim",
			"terminal + execute_code → first keeps run_terminal_command, second virtualizes",
			"dotted web.run → legalized virtual name, restores exactly",
		},
		Renames:        genericRenames,
		ReshapeWires:   map[string]bool{},
		FallbackRoutes: nil,
		TextRenderers:  nil,
		DetectNote:     "catch-all: always matches last, never translates on doubt.",
	}
}
