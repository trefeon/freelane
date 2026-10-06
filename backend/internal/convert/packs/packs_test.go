// Pack registry tests: frozen names, union completeness, detection
// priority, and the pi-windows variant contract.
package packs

import (
	"reflect"
	"testing"
)

func funcTool(name string) map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": "test tool " + name,
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{"x": map[string]any{"type": "string"}},
			},
		},
	}
}

func toolsOf(names ...string) []any {
	out := make([]any, 0, len(names))
	for _, n := range names {
		out = append(out, funcTool(n))
	}
	return out
}

func TestFrozenPackNames(t *testing.T) {
	all := All()
	want := []string{NameOMP, NamePiWindows, NamePi, NameCodex, NameGeneric}
	if len(all) != len(want) {
		t.Fatalf("pack count = %d, want %d", len(all), len(want))
	}
	for i, name := range want {
		if all[i].Name != name {
			t.Fatalf("pack[%d] = %q, want %q (priority order frozen)", i, all[i].Name, name)
		}
		if _, ok := ByName(name); !ok {
			t.Fatalf("ByName(%q) missing", name)
		}
	}
}

func TestPackCapabilities(t *testing.T) {
	omp, _ := ByName(NameOMP)
	if omp.Caps != (Capabilities{FloorOnly: true, ReshapeArgs: true, TextFallback: true}) {
		t.Fatalf("omp caps = %+v", omp.Caps)
	}
	for _, name := range []string{NamePi, NamePiWindows} {
		p, _ := ByName(name)
		if p.Caps != (Capabilities{FloorOnly: false, ReshapeArgs: true, TextFallback: true}) {
			t.Fatalf("%s caps = %+v", name, p.Caps)
		}
	}
	for _, name := range []string{NameCodex, NameGeneric} {
		p, _ := ByName(name)
		if p.Caps != (Capabilities{}) {
			t.Fatalf("%s caps = %+v, want rename-only zero caps", name, p.Caps)
		}
		if p.Family != FamilyNone {
			t.Fatalf("%s family = %d, want FamilyNone", name, p.Family)
		}
	}
	for _, name := range []string{NameOMP, NamePi, NamePiWindows, NameCodex, NameGeneric} {
		p, _ := ByName(name)
		if p.Summary == "" || p.Reminder == "" || len(p.Examples) == 0 || p.DetectNote == "" {
			t.Fatalf("%s manifest incomplete (need summary+reminder+examples+detect note)", name)
		}
	}
}

func TestRenameUnionComplete(t *testing.T) {
	union := RenameUnion()
	if len(union) != 106 {
		t.Fatalf("union size = %d, want 106 (pre-pack clientToOfficial)", len(union))
	}
	rows := map[string]string{
		// omp rider
		"find": "glob",
		// pi core (shared with generic harnesses via the union)
		"read": "read_files", "edit": "str_replace", "write": "write_file",
		"bash": "run_terminal_command", "grep": "code_search", "ls": "list_directory",
		// pi-windows variant row
		"powershell": "run_terminal_command",
		// codex rows
		"shell": "run_terminal_command", "shell_command": "run_terminal_command",
		"local_shell": "run_terminal_command", "container_exec": "run_terminal_command",
		"exec_command": "run_terminal_command", "exec": "run_terminal_command",
		// generic rows across harnesses
		"view": "read_files", "codebase_search": "code_search", "terminal": "run_terminal_command",
		"execute_code": "run_terminal_command", "search_web": "web_search",
		"fetch_url_content": "read_url", "file_glob_search": "glob",
		"strreplace": "str_replace", "multi_edit": "str_replace",
		"web.fetch": "read_url", "developer.shell": "run_terminal_command",
	}
	for client, wire := range rows {
		if got := union[client]; got != wire {
			t.Fatalf("union[%q] = %q, want %q", client, got, wire)
		}
	}
	// generic passthrough: unknown names claim nothing.
	if _, _, ok := ResolveRename("some_future_tool"); ok {
		t.Fatal("ResolveRename claimed an unknown tool")
	}
	// claim attribution per pack.
	owners := map[string]string{
		"find": NameOMP, "powershell": NamePiWindows, "read": NamePi,
		"exec_command": NameCodex, "codebase_search": NameGeneric,
	}
	for client, wantPack := range owners {
		_, pack, ok := ResolveRename(client)
		if !ok || pack != wantPack {
			t.Fatalf("ResolveRename(%q) pack = %q,%v want %q", client, pack, ok, wantPack)
		}
	}
}

func TestPackForPriority(t *testing.T) {
	// OMP wins over pi-shaped subsets (checked first, unchanged).
	ompTools := append(toolsOf("read", "bash", "edit", "write"),
		map[string]any{"type": "function", "function": map[string]any{
			"name":        "eval",
			"description": "e",
			"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
		}},
		map[string]any{"type": "function", "function": map[string]any{
			"name":        "learn",
			"description": "l",
			"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
		}},
	)
	if got := PackFor(ompTools); got.Name != NameOMP {
		t.Fatalf("PackFor omp-shaped = %q", got.Name)
	}
	// OMP intent fingerprint.
	intent := []any{map[string]any{"type": "function", "function": map[string]any{
		"name":        "read",
		"description": "r",
		"parameters":  map[string]any{"type": "object", "properties": map[string]any{"i": map[string]any{"type": "string"}}},
	}}}
	if got := PackFor(intent); got.Name != NameOMP {
		t.Fatalf("PackFor intent-i = %q", got.Name)
	}
	// pi-windows: pi subset declaring powershell.
	if got := PackFor(toolsOf("read", "bash", "powershell", "edit")); got.Name != NamePiWindows {
		t.Fatalf("PackFor pi-windows = %q", got.Name)
	}
	// pi default and read-only sessions stay pi.
	if got := PackFor(toolsOf("read", "bash", "edit", "write")); got.Name != NamePi {
		t.Fatalf("PackFor pi default = %q", got.Name)
	}
	if got := PackFor(toolsOf("read", "grep", "find", "ls")); got.Name != NamePi {
		t.Fatalf("PackFor pi read-only = %q", got.Name)
	}
	// pi edit-schema fingerprint with extension tools.
	ext := append(toolsOf("read", "custom_spawner"),
		map[string]any{"type": "function", "function": map[string]any{
			"name":        "edit",
			"description": "e",
			"parameters": map[string]any{"type": "object", "properties": map[string]any{
				"edits": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "object", "properties": map[string]any{"oldText": map[string]any{"type": "string"}, "newText": map[string]any{"type": "string"}}},
				},
			}},
		}},
	)
	if got := PackFor(ext); got.Name != NamePi {
		t.Fatalf("PackFor pi fingerprint = %q", got.Name)
	}
	// codex shell row.
	if got := PackFor(toolsOf("exec_command", "read", "new_context")); got.Name != NameCodex {
		t.Fatalf("PackFor codex = %q", got.Name)
	}
	// codex spawner pair without shell rows.
	if got := PackFor(toolsOf("new_context", "wait", "spawn_agent")); got.Name != NameCodex {
		t.Fatalf("PackFor codex pair = %q", got.Name)
	}
	// generic catch-all (Reasonix wait+task: no new_context, no shell row).
	if got := PackFor(toolsOf("wait", "task", "complete_step")); got.Name != NameGeneric {
		t.Fatalf("PackFor generic = %q", got.Name)
	}
	if got := PackFor(toolsOf("codebase_search", "custom_tool")); got.Name != NameGeneric {
		t.Fatalf("PackFor generic tools = %q", got.Name)
	}
}

// TestPiWindowsMatchesPi pins the variant contract: identical behavior
// tables and capabilities to pi; only detect fingerprint, rename-subset
// ownership, and prose differ.
func TestPiWindowsMatchesPi(t *testing.T) {
	pi, _ := ByName(NamePi)
	win, _ := ByName(NamePiWindows)
	if win.Family != FamilyPi || pi.Family != FamilyPi {
		t.Fatal("variant family drift")
	}
	if win.Caps != pi.Caps {
		t.Fatalf("variant caps drift: %+v vs %+v", win.Caps, pi.Caps)
	}
	if !reflect.DeepEqual(win.ReshapeWires, pi.ReshapeWires) {
		t.Fatal("variant reshape gate drift")
	}
	if !reflect.DeepEqual(win.TextRenderers, pi.TextRenderers) {
		t.Fatal("variant renderer table drift")
	}
	if win.Renames["powershell"] != "run_terminal_command" {
		t.Fatal("variant must own the powershell row")
	}
	if _, dup := pi.Renames["powershell"]; dup {
		t.Fatal("pi must not repeat the variant-owned powershell row")
	}
}
