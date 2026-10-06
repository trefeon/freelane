// Reshape/fallback pack tests: totality (unknown/invalid passes through,
// never fails the turn), family fan-out parity, and the pi-windows matrix
// case (one pack + corpus rows + matrix case demonstration).
package packs

import (
	"encoding/json"
	"testing"
)

func mustArgs(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	return in
}

func TestFanoutTotal(t *testing.T) {
	// Unknown wires pass through on both families.
	for _, fam := range []TranslateFamily{FamilyOMP, FamilyPi} {
		if out := Fanout(fam, "nope_not_a_tool", mustArgs(t, map[string]any{"a": 1}), false); out != nil {
			t.Fatalf("fam %d unknown wire reshaped", fam)
		}
	}
	// FamilyNone never reshapes on doubt.
	if out := Fanout(FamilyNone, "read_files", mustArgs(t, map[string]any{"paths": []any{"a"}}), false); out != nil {
		t.Fatal("FamilyNone reshaped")
	}
	// Shapes carrying nothing usable pass through, never blanked.
	empties := []struct {
		wire string
		in   map[string]any
	}{
		{"read_files", map[string]any{}},
		{"read_files", map[string]any{"paths": []any{}}},
		{"str_replace", map[string]any{"path": "a"}},
		{"glob", map[string]any{}},
		{"write_todos", map[string]any{}},
		{"find", map[string]any{}},
		{"gravity_index", map[string]any{"action": "search"}},
		{"task", map[string]any{}},
		{"ask_user", map[string]any{}},
		{"read_url", map[string]any{}},
		{"skill", map[string]any{}},
	}
	for _, fam := range []TranslateFamily{FamilyOMP, FamilyPi} {
		for _, tc := range empties {
			if out := Fanout(fam, tc.wire, tc.in, false); out != nil {
				t.Fatalf("fam %d %s empty shape reshaped to %v", fam, tc.wire, out)
			}
		}
	}
	// Legacy: a present-but-unusable todos value reads back as a view on
	// OMP (todoItems reports ok with zero titles). Pinned, not fixed. On
	// pi the gate passes write_todos through untouched — the text
	// fallback (checklist render), not a verbatim relay, owns it.
	outs := Fanout(FamilyOMP, "write_todos", map[string]any{"todos": "not-an-array"}, false)
	if len(outs) != 1 || outs[0]["op"] != "view" {
		t.Fatalf("omp malformed todos = %v, want view", outs)
	}
	if out := Fanout(FamilyPi, "write_todos", map[string]any{"todos": "not-an-array"}, false); out != nil {
		t.Fatalf("pi malformed todos reshaped: %v", out)
	}
}

func TestFanoutFamilyParity(t *testing.T) {
	// read_files: OMP drops offset/limit, pi keeps them. Args arrive as
	// JSON numbers in production (UseNumber/float64); numField only honors
	// those, so the test uses float64 like the wire does.
	in := map[string]any{"paths": []any{map[string]any{"path": "a", "offset": float64(2), "limit": float64(5)}}}
	omp := Fanout(FamilyOMP, "read_files", in, false)
	if len(omp) != 1 || omp[0]["path"] != "a" || len(omp[0]) != 1 {
		t.Fatalf("omp read = %v", omp)
	}
	piOut := Fanout(FamilyPi, "read_files", in, false)
	if len(piOut) != 1 || piOut[0]["path"] != "a" {
		t.Fatalf("pi read = %v", piOut)
	}
	// str_replace: OMP fans out one edit per replacement; pi batches.
	edit := map[string]any{"path": "f", "replacements": []any{
		map[string]any{"oldString": "a", "newString": "b"},
		map[string]any{"oldString": "c", "newString": "d"},
	}}
	if outs := Fanout(FamilyOMP, "str_replace", edit, false); len(outs) != 2 {
		t.Fatalf("omp edit fanout = %v", outs)
	}
	if outs := Fanout(FamilyPi, "str_replace", edit, false); len(outs) != 1 {
		t.Fatalf("pi edit batch = %v", outs)
	}
	// glob: ex-find only on OMP.
	glob := map[string]any{"pattern": "foo", "cwd": "src"}
	ompFind := Fanout(FamilyOMP, "glob", glob, true)
	if len(ompFind) != 1 || ompFind[0]["query"] != "foo" {
		t.Fatalf("omp ex-find = %v", ompFind)
	}
	if outs := Fanout(FamilyOMP, "glob", glob, false); len(outs) != 1 || outs[0]["path"] != "foo" {
		t.Fatalf("omp glob = %v", outs)
	}
	if outs := Fanout(FamilyPi, "glob", glob, false); len(outs) != 1 || outs[0]["path"] != "foo" {
		t.Fatalf("pi glob = %v", outs)
	}
	// pi gates non-core wires: task/web_search pass through for pi.
	task := map[string]any{"task": "do it"}
	if outs := Fanout(FamilyPi, "task", task, false); outs != nil {
		t.Fatalf("pi task reshaped: %v", outs)
	}
	// ...while OMP normalizes the same shape (rule reached via gate in core).
	if outs := Fanout(FamilyOMP, "task", task, false); len(outs) != 1 {
		t.Fatalf("omp task = %v", outs)
	}
}

func TestResolveRule(t *testing.T) {
	if got := ResolveRule("read_files"); got != "read_files" {
		t.Fatalf("wire-first = %q", got)
	}
	if got := ResolveRule("read"); got != "read_files" {
		t.Fatalf("omp vocab = %q", got)
	}
	if got := ResolveRule("mcp__task"); got != "task" {
		t.Fatalf("namespaced task = %q", got)
	}
	if got := ResolveRule("custom_tool"); got != "custom_tool" {
		t.Fatalf("unknown = %q", got)
	}
}

// TestPiWindowsMatrix is the onboarding matrix case for the variant pack:
// a Windows pi session's tools resolve through the union, claim the right
// packs, reshape through the shared pi fanout, and degrade unroutable
// calls to text — end to end at the pack layer.
func TestPiWindowsMatrix(t *testing.T) {
	tools := toolsOf("read", "bash", "powershell", "edit", "write", "grep", "find", "ls")
	if got := PackFor(tools); got.Name != NamePiWindows {
		t.Fatalf("pack = %q, want pi-windows", got.Name)
	}
	// Every tool claims a rename row; powershell claims the variant.
	for _, name := range []string{"read", "bash", "powershell", "edit", "write", "grep", "find", "ls"} {
		wire, pack, ok := ResolveRename(name)
		if !ok || wire == "" {
			t.Fatalf("tool %q unclaimed", name)
		}
		if name == "powershell" && pack != NamePiWindows {
			t.Fatalf("powershell claimed by %q", pack)
		}
	}
	// Shared pi fanout over the variant session's calls.
	readArgs := map[string]any{"paths": []any{"main.go"}}
	outs := Fanout(FamilyPi, "read_files", readArgs, false)
	raw, _ := json.Marshal(outs[0])
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded["path"] != "main.go" {
		t.Fatalf("variant read = %v", outs)
	}
	// Unroutable todo degrades to text, never relays.
	text, out := ClassifyTextFallback(FamilyPi, "write_todos",
		`{"todos":[{"task":"ship it","completed":true}]}`, nil)
	if out != OutcomeRender || text == "" {
		t.Fatalf("variant todo = %q,%d", text, out)
	}
	// Routable extension names stay real calls.
	routable := func(wire string) bool { return wire == "web_search" }
	if _, out := ClassifyTextFallback(FamilyPi, "web_search", `{"query":"x"}`, routable); out != OutcomeNone {
		t.Fatal("routable extension rendered")
	}
}

func TestClassifyTextFallback(t *testing.T) {
	// OMP floor renders and absorbs.
	text, out := ClassifyTextFallback(FamilyOMP, "suggest_followups",
		`{"followups":[{"prompt":"next"}]}`, nil)
	if out != OutcomeRender || text == "" {
		t.Fatalf("followups = %q,%d", text, out)
	}
	if _, out := ClassifyTextFallback(FamilyOMP, "report_project_profile", `{}`, nil); out != OutcomeAbsorb {
		t.Fatalf("telemetry = %d, want absorb", out)
	}
	if _, out := ClassifyTextFallback(FamilyOMP, "read_files", `{"paths":["a"]}`, nil); out != OutcomeNone {
		t.Fatalf("ordinary = %d", out)
	}
	// OMP empty-gravity guard renders; query-ful falls through.
	if _, out := ClassifyTextFallback(FamilyOMP, "gravity_index", `{"action":"search"}`, nil); out != OutcomeRender {
		t.Fatalf("empty gravity = %d", out)
	}
	if _, out := ClassifyTextFallback(FamilyOMP, "gravity_index", `{"query":"x"}`, nil); out != OutcomeNone {
		t.Fatalf("query gravity = %d", out)
	}
	// Invalid args absorb, never crash.
	if _, out := ClassifyTextFallback(FamilyOMP, "suggest_followups", `{oops`, nil); out != OutcomeAbsorb {
		t.Fatalf("invalid args = %d", out)
	}
	if _, out := ClassifyTextFallback(FamilyPi, "write_todos", `{oops`, nil); out != OutcomeAbsorb {
		t.Fatalf("pi invalid args = %d", out)
	}
	// Rename-only families never classify.
	if _, out := ClassifyTextFallback(FamilyNone, "suggest_followups", `{}`, nil); out != OutcomeNone {
		t.Fatalf("generic = %d", out)
	}
}

func TestHasUnroutable(t *testing.T) {
	if !HasUnroutable(FamilyOMP, "suggest_followups", nil) {
		t.Fatal("omp floor renderable missed")
	}
	if !HasUnroutable(FamilyOMP, "report_project_profile", nil) {
		t.Fatal("omp telemetry absorb missed")
	}
	if HasUnroutable(FamilyOMP, "read_files", nil) {
		t.Fatal("omp ordinary flagged")
	}
	if !HasUnroutable(FamilyPi, "write_todos", nil) {
		t.Fatal("pi todo missed")
	}
	never := func(string) bool { return true }
	if HasUnroutable(FamilyPi, "write_todos", never) {
		t.Fatal("pi routable flagged")
	}
	if HasUnroutable(FamilyNone, "write_todos", nil) {
		t.Fatal("generic flagged")
	}
}
