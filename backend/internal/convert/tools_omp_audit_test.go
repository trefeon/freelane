package convert

import (
	"encoding/json"
	"strings"
	"testing"
)

// Slice-A OMP audit regressions (2026-10-04): every call the proxy delivers
// to OMP must carry the exact offered OMP name with schema-valid args under
// the live OMP 18.5.1 registries, resolved from the installed
// @oh-my-pi/pi-coding-agent package (never stale docs):
//
//   - BUILTIN_TOOL_NAMES (src/tools/builtin-names.ts): read, bash, edit,
//     ast_grep, ast_edit, ask, debug, ida, eval, github, glob, grep, find,
//     lsp, checkpoint, rewind, context_notes, new_context, security_scan,
//     task, wait, todo, web_search, write, memory_edit, retain, recall,
//     reflect, learn, manage_skill (+ hidden yield/goal/think).
//   - task.batch defaults TRUE (src/task/settings.ts:195-199); the batch
//     shape requires non-empty context + non-empty tasks[] with per-item
//     task, and no top-level task alongside (src/task/index.ts
//     validateSpawnParams:248-281).
//   - ask QuestionItem {id, question, options[], header?, multi?}
//     (src/tools/ask.ts:60-83); CLI ask_user carries {header, multiSelect}.
//   - edit replace {path, old_string, new_string, replace_all?}
//     (src/edit/schemas.ts:3-8); CLI str_replace carries per-replacement
//     allowMultiple.

func auditArgsMap(t *testing.T, args string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(args), &m); err != nil {
		t.Fatalf("emitted args not JSON %q: %v", args, err)
	}
	return m
}

func auditOMPMapper(t *testing.T) ToolMapper {
	t.Helper()
	return parityMapper(t, parityOMPBody)
}

// A synthesized task batch without context is rejected by OMP's batch
// contract ("Missing `context`", task/index.ts:277-279): the turn burns a
// full model round trip and fails deterministically. The synthesis must
// therefore carry a non-empty context — preserved when the model supplied
// one, derived from the singular instruction otherwise.
func TestAuditTaskBatchContextRequired(t *testing.T) {
	m := ToolMapper{family: familyOMP}

	got, ok := m.ReshapeArgsFor("task", `{"agent":"researcher","task":"audit the auth flow"}`)
	if !ok {
		t.Fatal("singular task = passthrough, want tasks[] synthesis")
	}
	emitted := auditArgsMap(t, got)
	items, _ := emitted["tasks"].([]any)
	if len(items) == 0 {
		t.Fatal("synthesized tasks[] is empty")
	}
	first, _ := items[0].(map[string]any)
	if first["task"] != "audit the auth flow" {
		t.Errorf("tasks[0].task = %v, want the singular instruction", first["task"])
	}
	if ctx, _ := emitted["context"].(string); strings.TrimSpace(ctx) == "" {
		t.Errorf("synthesized batch context = %q, want non-empty (OMP batch rejects context-less calls)", emitted["context"])
	}

	// A model-supplied context is never overridden.
	got, ok = m.ReshapeArgsFor("task", `{"task":"ship it","context":"release train"}`)
	if !ok {
		t.Fatal("task with context = passthrough, want synthesis")
	}
	if ctx := auditArgsMap(t, got)["context"]; ctx != "release train" {
		t.Errorf("context = %v, want the model-supplied value preserved", ctx)
	}
	// No instruction text at all: nothing dispatchable to synthesize (an
	// item without `task` fails the same contract) — passthrough so the
	// harness errors exactly as today.
	if got, ok := m.ReshapeArgsFor("task", `{"name":"sub","agent":"coder"}`); ok {
		t.Errorf("task without instruction = %q, want passthrough", got)
	}
}

// ask_user questions carrying the CLI multi/header vocabulary must keep it:
// OMP declares the same fields (multi, header) and a dropped multiSelect
// silently downgrades a checkbox question to single-select.
func TestAuditAskCarriesMultiAndHeader(t *testing.T) {
	m := ToolMapper{family: familyOMP}
	askArgs := `{"questions":[{"question":"Ship it?","header":"Release","multiSelect":true,"options":[{"label":"Yes"},{"label":"No","description":"hold"}]}]}`
	reshaped, ok := m.ReshapeArgsFor("ask_user", askArgs)
	if !ok {
		t.Fatal("ask_user = passthrough, want reshape")
	}
	emitted := auditArgsMap(t, reshaped)
	qs, _ := emitted["questions"].([]any)
	if len(qs) != 1 {
		t.Fatalf("questions = %v, want 1", emitted["questions"])
	}
	q, _ := qs[0].(map[string]any)
	if q["header"] != "Release" {
		t.Errorf("header = %v, want Release carried from the CLI question", q["header"])
	}
	if q["multi"] != true {
		t.Errorf("multi = %v, want true carried from multiSelect", q["multi"])
	}
	if q["id"] == "" || q["question"] == "" {
		t.Errorf("question lost id/question: %v", q)
	}
	if opts, _ := q["options"].([]any); len(opts) != 2 {
		t.Errorf("options = %v, want both labels preserved", q["options"])
	}

	// Without the CLI extras the shape is unchanged (no invented keys).
	plain, ok := m.ReshapeArgsFor("ask_user", `{"questions":[{"question":"ok?","options":[{"label":"yes"}]}]}`)
	if !ok {
		t.Fatal("plain ask_user = passthrough, want reshape")
	}
	q0 := auditArgsMap(t, plain)["questions"].([]any)[0].(map[string]any)
	if _, has := q0["multi"]; has {
		t.Errorf("multi invented on a single-select question: %v", q0)
	}
	if _, has := q0["header"]; has {
		t.Errorf("header invented on a header-less question: %v", q0)
	}
}

// CLI per-replacement allowMultiple maps 1:1 onto OMP replace_all.
// Dropping it silently narrows a replace-all edit to a single occurrence:
// the file diverges and later replacements in the same fan-out may no
// longer match.
func TestAuditStrReplaceCarriesReplaceAll(t *testing.T) {
	m := ToolMapper{family: familyOMP}
	bodies, ok := m.ReshapeArgsFanout("str_replace",
		`{"path":"f.go","replacements":[{"oldString":"a","newString":"b","allowMultiple":true},{"oldString":"c","newString":"d"}]}`)
	if !ok || len(bodies) != 2 {
		t.Fatalf("fanout = (%v, %d), want (true, 2)", ok, len(bodies))
	}
	first := auditArgsMap(t, bodies[0])
	if first["replace_all"] != true {
		t.Errorf("call[0] = %s, want replace_all:true carried from allowMultiple", bodies[0])
	}
	second := auditArgsMap(t, bodies[1])
	if _, has := second["replace_all"]; has {
		t.Errorf("call[1] = %s, want no replace_all (allowMultiple absent)", bodies[1])
	}
	if first["path"] != "f.go" || first["old_string"] != "a" || first["new_string"] != "b" {
		t.Errorf("call[0] lost path/pair: %s", bodies[0])
	}
}

// End-to-end acceptance pin: every ruled wire name through the full
// non-streaming legs (fallback -> reshape -> restore, the exact order the
// chat/Anthropic/Responses relays use) must arrive under the offered OMP
// name with the required args keys of the live OMP schema present.
func TestAuditOMPEmittedCallValidity(t *testing.T) {
	m := auditOMPMapper(t)
	rows := []struct {
		wire string
		args string
		name string
		keys []string
	}{
		{"read_files", `{"paths":["a.go"]}`, "read", []string{"path"}},
		{"str_replace", `{"path":"f","replacements":[{"oldString":"a","newString":"b"}]}`, "edit", []string{"path", "old_string", "new_string"}},
		{"run_terminal_command", `{"command":"go test"}`, "bash", []string{"command"}},
		{"code_search", `{"pattern":"TODO"}`, "grep", []string{"pattern"}},
		{"glob", `{"pattern":"src/*.go"}`, "glob", []string{"path"}},
		{"find", `{"pattern":"auth refresh"}`, "find", []string{"query", "grep_keywords"}},
		{"write_file", `{"path":"n.txt","content":"hi"}`, "write", []string{"path", "content"}},
		{"write_todos", `{"todos":[{"task":"a","completed":false}]}`, "todo", []string{"op"}},
		{"web_search", `{"query":"q"}`, "web_search", []string{"query"}},
		{"gravity_index", `{"action":"search","query":"svc"}`, "web_search", []string{"query"}},
		{"ask_user", `{"questions":[{"question":"q?","options":[{"label":"y"}]}]}`, "ask", []string{"questions"}},
		{"read_url", `{"url":"https://example.com"}`, "read", []string{"path"}},
		{"skill", `{"name":"x"}`, "read", []string{"path"}},
		{"task", `{"agent":"researcher","task":"audit"}`, "task", []string{"tasks", "context"}},
	}
	for _, row := range rows {
		calls, text := nonStreamingResult(t, m, row.wire, "call_1", row.args)
		if text != "" {
			t.Errorf("%s: unexpectedly rendered as text %q", row.wire, text)
			continue
		}
		if len(calls) != 1 {
			t.Errorf("%s: calls = %d, want exactly 1 (no fan-out on single shapes)", row.wire, len(calls))
			continue
		}
		if calls[0].Name != row.name {
			t.Errorf("%s: name = %q, want offered OMP name %q", row.wire, calls[0].Name, row.name)
		}
		if calls[0].ID != "call_1" {
			t.Errorf("%s: id = %q, want the upstream id preserved", row.wire, calls[0].ID)
		}
		emitted := auditArgsMap(t, calls[0].Arguments)
		for _, k := range row.keys {
			v, present := emitted[k]
			if !present {
				t.Errorf("%s: args missing required OMP key %q: %s", row.wire, k, calls[0].Arguments)
				continue
			}
			if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" && k != "new_string" {
				t.Errorf("%s: required OMP key %q is blank: %s", row.wire, k, calls[0].Arguments)
			}
		}
	}
}

// Same-name parallel fan-out must yield separate objects with unique stable
// ids: two read_files + one str_replace in one turn expand to five
// dispatchable calls the client echoes results against per id.
func TestAuditSameNameParallelFanoutIDs(t *testing.T) {
	m := auditOMPMapper(t)
	mk := func(id, name, args string) any {
		return map[string]any{
			"id":   id,
			"type": "function",
			"function": map[string]any{
				"name":      name,
				"arguments": args,
			},
		}
	}
	tcs := []any{
		mk("call_A", "read_files", `{"paths":["a.go","b.go"]}`),
		mk("call_B", "read_files", `{"paths":["c.go"]}`),
		mk("call_C", "str_replace", `{"path":"f","replacements":[{"oldString":"a","newString":"b"},{"oldString":"c","newString":"d"}]}`),
	}
	expanded, changed := m.ReshapeMessageCalls(tcs)
	if !changed {
		t.Fatal("ReshapeMessageCalls = unchanged, want fan-out")
	}
	if len(expanded) != 5 {
		t.Fatalf("expanded = %d calls, want 5 (2+1 reads, 2 edits)", len(expanded))
	}
	wantIDs := []string{"call_A", "call_A-fanout-1", "call_B", "call_C", "call_C-fanout-1"}
	seen := map[string]bool{}
	for i, raw := range expanded {
		tc, _ := raw.(map[string]any)
		id, _ := tc["id"].(string)
		if id != wantIDs[i] {
			t.Errorf("call[%d] id = %q, want %q (order + separate identity)", i, id, wantIDs[i])
		}
		if seen[id] {
			t.Errorf("duplicate dispatch id %q: parallel calls collapse in the client", id)
		}
		seen[id] = true
		fn, _ := tc["function"].(map[string]any)
		args, _ := fn["arguments"].(string)
		if !json.Valid([]byte(args)) {
			t.Errorf("call[%d] args not valid JSON: %q", i, args)
		}
	}
}
