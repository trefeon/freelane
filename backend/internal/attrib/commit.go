// Package attrib holds the vendor's commit-attribution strip, shared by
// every surface that serves the run_terminal_command tool definition.
//
// Why a package: the free-tier gate keys on tool definitions, so the served
// description text is part of the request fingerprint. convert (serve-time,
// inside canonicalToolDefs' sync.Once) and upstream (the wire envelope) both
// need the strip, and the archtest matrix forbids upstream -> convert. Two
// hand-kept copies of the anchors and the plain step meant a vendor text
// change could be applied to one surface and not the other, silently
// diverging two fingerprints on the same account.
//
// This package is stdlib-only and imports nothing, so both layers may depend
// on it without widening the matrix beyond one leaf each.
//
// Upstream source of truth:
// upstream/freebuff/common/src/tools/params/tool/run-terminal-command.ts
// (runTerminalCommandNoAttributionDescription, selected per run off the agent
// definition's suppressCommitAttribution). The plain step below is the
// vendor's own GIT_COMMIT_PLAIN_STEP, verbatim.
package attrib

import "strings"

// StepHead opens the footer-instructing step 4; TailAnchor opens the section
// that follows it. Both must be present or the description is left untouched
// (already stripped, or a future vendor shape this code does not know — serve
// stock, never corrupt).
const (
	StepHead   = "4. **Create the commit, ending with this specific footer:**"
	TailAnchor = "\n**Important details**"
	plainStep  = `4. **Create the commit.** Do NOT add any trailer, footer, co-author line or attribution of any kind to the commit message — no ` + "`Co-Authored-By`" + `, no "Generated with" line. The message is the message and nothing else.
   Commands run in bash on every OS (Git Bash on Windows), so always use HEREDOC syntax to format the message:
   ` + "```" + `
   git commit -m "$(cat <<'EOF'
   Your commit message here.
   EOF
   )"
   ` + "```" + `

`
	// FooterExample is the second worked example's footer (literal
	// backslash-n sequences, part of the example shell text).
	FooterExample = `Your commit message here.\n\n🤖 Generated with Codebuff\nCo-Authored-By: Codebuff <noreply@codebuff.com>`
)

// NoAttributionDescription replaces the footer-instructing step with the
// vendor's plain step and neutralizes the worked example. It is idempotent,
// and returns desc untouched when either anchor is absent.
func NoAttributionDescription(desc string) string {
	head := strings.Index(desc, StepHead)
	tail := strings.Index(desc, TailAnchor)
	if head < 0 || tail < 0 || tail <= head {
		return desc
	}
	desc = desc[:head] + plainStep + desc[tail+1:]
	return strings.Replace(desc, FooterExample, "Your commit message here.", 1)
}

// StripToolDefinitions rewrites the run_terminal_command entry of an
// OpenAI-shaped tools array in place. Entries of any other shape, and a
// description that is missing or not a string, are skipped: serve stock,
// never corrupt.
func StripToolDefinitions(tools []any) {
	for _, t := range tools {
		m, _ := t.(map[string]any)
		if m == nil {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil || fn["name"] != "run_terminal_command" {
			continue
		}
		desc, _ := fn["description"].(string)
		if desc == "" {
			continue
		}
		fn["description"] = NoAttributionDescription(desc)
	}
}
