package lanes

import "testing"

// TestResolveModelSuffixStripping pins the simplified resolution: suffix
// stripping only (MODEL_ALIASES is excised — unknown ids are never remapped).
// The gateway NEVER auto-upgrades base models to their -max variants (those
// are per-account upstream provisions), so "(max)"/":max" suffixes resolve to
// the bare base id.
func TestResolveModelSuffixStripping(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"deepseek-v4-pro(high)", "deepseek-v4-pro"},
		{"deepseek-v4-pro(medium)", "deepseek-v4-pro"},
		{"deepseek-v4-pro(low)", "deepseek-v4-pro"},
		{"deepseek-v4-pro:high", "deepseek-v4-pro"},
		{" deepseek-v4-pro(high) ", "deepseek-v4-pro"},
		{"deepseek-v4-pro(max)", "deepseek-v4-pro"},
		{"deepseek-v4-pro:max", "deepseek-v4-pro"},
		{"deepseek/deepseek-v4-pro(max)", "deepseek/deepseek-v4-pro"},
		{"deepseek/deepseek-v4-flash(max)", "deepseek/deepseek-v4-flash"},
		{"openai/gpt-5.6-luna(max)", "openai/gpt-5.6-luna"},
		{"deepseek/deepseek-v4-flash-max", "deepseek/deepseek-v4-flash-max"},
		{"openai/gpt-5.6-luna-max", "openai/gpt-5.6-luna-max"},
		{"minimax/minimax-m3(high)", "minimax/minimax-m3"},
		{"minimax/minimax-m3(max)", "minimax/minimax-m3"},
		{"gpt-4o", "gpt-4o"},
		{"gpt-4o(max)", "gpt-4o"},
		// Claude Code 1M-context marker (reference/agents/claude-code):
		// "[1m]"/"[200k]" strip to the bare id.
		{"deepseek/deepseek-v4-flash[1m]", "deepseek/deepseek-v4-flash"},
		{"deepseek/deepseek-v4-pro[200k]", "deepseek/deepseek-v4-pro"},
		{"gpt-4o[1m]", "gpt-4o"},
		{"claude-sonnet-4-5[1m]", "claude-sonnet-4-5"},
		{"unknown", "unknown"},
	}

	for _, tc := range cases {
		if got := ResolveModel(tc.input); got != tc.want {
			t.Errorf("ResolveModel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

// TestResolveModelIdentity pins the simplification: MODEL_ALIASES is excised
// — ids resolve to themselves (suffix stripping aside), so a short id like
// "gpt-4o" is NOT rewritten.
func TestResolveModelIdentity(t *testing.T) {
	if got := ResolveModel("gpt-4o"); got != "gpt-4o" {
		t.Errorf("ResolveModel(gpt-4o) = %q, want gpt-4o (no alias rewriting)", got)
	}
	if got := ResolveModel("unknown"); got != "unknown" {
		t.Errorf("ResolveModel(unknown) = %q, want unknown", got)
	}
	if got := ResolveModel("  "); got != "" {
		t.Errorf("ResolveModel(blank) = %q, want empty", got)
	}
}

// TestResolveModelMaxUpgradeRemoved pins the simplification: no model id is
// ever auto-upgraded to a -max variant — the suffix is stripped and the base
// id returned, exactly as upstream expects for non-provisioned accounts.
func TestResolveModelMaxUpgradeRemoved(t *testing.T) {
	cases := []struct{ input, want string }{
		{"deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-pro"},
		{"deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-flash"},
		{"openai/gpt-5.6-luna", "openai/gpt-5.6-luna"},
		{"deepseek-v4-pro", "deepseek-v4-pro"},
		{"deepseek-v4-pro(max)", "deepseek-v4-pro"},
		{"openai/gpt-5.6-luna(max)", "openai/gpt-5.6-luna"},
	}
	for _, tc := range cases {
		if got := ResolveModel(tc.input); got != tc.want {
			t.Errorf("ResolveModel(%q) = %q, want %q (no auto-upgrade)", tc.input, got, tc.want)
		}
	}
}
