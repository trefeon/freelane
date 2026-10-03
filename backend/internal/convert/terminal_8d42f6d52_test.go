package convert

import (
	"testing"
)

// 8d42f6d52 wire port: run-terminal-command input shape is unchanged.
// Upstream common/src/tools/params/tool/run-terminal-command.ts at 8d42f6d52
// reorders terminalCommandOutputSchema (background stdoutPath/stderrPath/message
// variant first), rewrites buildDescription, and rewords the git-commit tail —
// all vendor UI copy / output shapes the proxy relays opaquely. The input
// schema the proxy translates on (command, process_type, cwd, timeout_seconds)
// is byte-identical, so the canonical key pin below stays green without a
// re-capture of testdata/cli-tools.json (fingerprint change needs a live
// 503/403 probe per tools_attribution.go, out of lane scope).

func TestRunTerminalCommandInputKeysMatchUpstream8d42f6d52(t *testing.T) {
	want := map[string]bool{"command": true, "process_type": true, "cwd": true, "timeout_seconds": true}
	got, ok := canonicalToolParameterKeys["run_terminal_command"]
	if !ok {
		t.Fatal("canonicalToolParameterKeys lacks run_terminal_command")
	}
	if len(got) != len(want) {
		t.Fatalf("run_terminal_command keys = %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("run_terminal_command keys missing %q (got %v)", k, got)
		}
	}
}
