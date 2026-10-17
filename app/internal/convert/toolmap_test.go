// Ported from backend/internal/convert/toolmap_test.go (M0 slice 9).

package convert

import (
	"encoding/json"
	"testing"
)

// TestToolMapperRequestRename pins the request-side wire-name legalization:
// grammar-illegal client names (dots, spaces) are legalized onto mcp__*
// forms, legal names — unknown custom ones included — ride verbatim, and
// tool_choice follows the rename.
func TestToolMapperRequestRename(t *testing.T) {
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[
		{"type":"function","function":{"name":"web.run","description":"Dotted name","parameters":{"type":"object","properties":{"url":{"type":"string"}}}}},
		{"type":"function","function":{"name":"bash","description":"Run a command","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}},
		{"type":"function","function":{"name":"my_custom_tool","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"read files","description":"Space in name","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}
	],"tool_choice":{"type":"function","function":{"name":"web.run"}}}`)

	out, mapper, err := NormalizeRequestMapped(body, "")
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatal(err)
	}

	names := map[string]map[string]any{}
	tools := payload["tools"].([]any)
	for _, tl := range tools {
		fn := tl.(map[string]any)["function"].(map[string]any)
		names[fn["name"].(string)] = fn
	}

	wireWebRun := LegalizeWireName("web.run")
	wireReadFiles := LegalizeWireName("read files")
	if _, ok := names[wireWebRun]; !ok {
		t.Errorf("web.run not legalized to %s: tools = %v", wireWebRun, payload["tools"])
	}
	if _, ok := names[wireReadFiles]; !ok {
		t.Errorf("read files not legalized to %s: tools = %v", wireReadFiles, payload["tools"])
	}
	// Legal names ride verbatim — including unknown custom ones.
	if _, ok := names["bash"]; !ok {
		t.Errorf("bash did not ride the wire verbatim: tools = %v", payload["tools"])
	}
	if _, ok := names["my_custom_tool"]; !ok {
		t.Errorf("legal custom tool name was not passed through verbatim: tools = %v", payload["tools"])
	}
	if _, ok := names["web.run"]; ok {
		t.Error("illegal client name still present after legalization")
	}

	// The client's declared description and schema ride untouched: only the
	// name is rewritten, the model fills args in client shape.
	wr := names[wireWebRun]
	if got := wr["description"]; got != "Dotted name" {
		t.Errorf("description = %v, want the client's definition untouched", got)
	}
	params := wr["parameters"].(map[string]any)
	if _, ok := params["properties"].(map[string]any)["url"]; !ok {
		t.Errorf("client schema not forwarded under the legalized name: %v", params)
	}

	// tool_choice follows the legalization.
	tc := payload["tool_choice"].(map[string]any)
	tcfn := tc["function"].(map[string]any)
	if tcfn["name"] != wireWebRun {
		t.Errorf("tool_choice name = %v, want %s", tcfn["name"], wireWebRun)
	}

	// The mapper restores both directions.
	if got := mapper.RestoreName(wireWebRun); got != "web.run" {
		t.Errorf("RestoreName(%s) = %q, want web.run", wireWebRun, got)
	}
	if got := mapper.RestoreName(wireReadFiles); got != "read files" {
		t.Errorf("RestoreName(%s) = %q, want read files", wireReadFiles, got)
	}
	if got := mapper.RestoreName("bash"); got != "bash" {
		t.Errorf("RestoreName(bash) = %q, want identity", got)
	}
}

// TestToolMapperResponseRestore pins the response-side restore on both chunk
// shapes: streaming delta.tool_calls and non-streaming message.tool_calls.
func TestToolMapperResponseRestore(t *testing.T) {
	wireWebRun := LegalizeWireName("web.run")
	wireReadFiles := LegalizeWireName("read files")
	mapper := NewToolMapper([]byte(`{"tools":[
		{"type":"function","function":{"name":"web.run","parameters":{"type":"object","properties":{"url":{"type":"string"}}}}},
		{"type":"function","function":{"name":"read files","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}
	]}`))
	if mapper.Len() != 2 {
		t.Fatalf("mapper entries = %d, want 2", mapper.Len())
	}

	streamChunk := map[string]any{
		"choices": []any{map[string]any{
			"delta": map[string]any{
				"tool_calls": []any{
					map[string]any{"index": float64(0), "function": map[string]any{"name": wireWebRun, "arguments": "{}"}},
				},
			},
		}},
	}
	if !mapper.FromUpstreamChunk(streamChunk) {
		t.Fatal("stream chunk unchanged by restore")
	}
	delta := streamChunk["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
	fn := delta["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "web.run" {
		t.Errorf("stream restored name = %v, want web.run", fn["name"])
	}

	jsonChunk := map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{
				"tool_calls": []any{
					map[string]any{"id": "c1", "function": map[string]any{"name": wireReadFiles}},
				},
			},
		}},
	}
	if !mapper.FromUpstreamChunk(jsonChunk) {
		t.Fatal("json chunk unchanged by restore")
	}
	msg := jsonChunk["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	jfn := msg["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if jfn["name"] != "read files" {
		t.Errorf("json restored name = %v, want read files", jfn["name"])
	}

	// Identity mapper never reports change.
	empty := ToolMapper{}
	if empty.FromUpstreamChunk(streamChunk) {
		t.Error("identity mapper changed a chunk")
	}
}

// TestToolMapperMcpVirtualizedRestore pins the collision-free MCP restore for
// a legalized name: an illegal client name becomes its mcp__* wire form on
// the request leg and must restore to the exact client name downstream, on
// both chunk shapes and the single-name path.
func TestToolMapperMcpVirtualizedRestore(t *testing.T) {
	wire := LegalizeWireName("Task.run")
	mapper := NewToolMapper([]byte(`{"tools":[
		{"type":"function","function":{"name":"Task.run","parameters":{"type":"object"}}}
	]}`))
	if mapper.Len() != 1 {
		t.Fatalf("mapper entries = %d, want 1 (Task.run legalized)", mapper.Len())
	}
	if got := mapper.RestoreName(wire); got != "Task.run" {
		t.Errorf("RestoreName(%s) = %q, want Task.run", wire, got)
	}
	chunk := map[string]any{"choices": []any{
		map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"function": map[string]any{"name": wire}},
		}}},
		map[string]any{"message": map[string]any{"tool_calls": []any{
			map[string]any{"function": map[string]any{"name": wire}},
		}}},
	}}
	if !mapper.FromUpstreamChunk(chunk) {
		t.Fatal("chunk with legalized name unchanged by restore")
	}
	for i, sel := range []string{"delta", "message"} {
		section := chunk["choices"].([]any)[i].(map[string]any)[sel].(map[string]any)
		fn := section["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
		if fn["name"] != "Task.run" {
			t.Errorf("%s restored name = %v, want Task.run", sel, fn["name"])
		}
	}
}

// TestToolMapperMcpNativePassthrough pins that a client-native mcp__* name
// with NO map entry (real MCP tool, passed through verbatim on the request
// leg) passes through byte-identical downstream — never blind-stripped.
func TestToolMapperMcpNativePassthrough(t *testing.T) {
	mapper := NewToolMapper([]byte(`{"tools":[
		{"type":"function","function":{"name":"mcp__my_tool","parameters":{"type":"object"}}}
	]}`))
	if mapper.Len() != 0 {
		t.Fatalf("mapper entries = %d, want 0 (native MCP name maps nothing)", mapper.Len())
	}
	if got := mapper.RestoreName("mcp__my_tool"); got != "mcp__my_tool" {
		t.Errorf("RestoreName(mcp__my_tool) = %q, want byte-identical passthrough", got)
	}
	chunk := map[string]any{"choices": []any{
		map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"function": map[string]any{"name": "mcp__my_tool"}},
		}}},
	}}
	if mapper.FromUpstreamChunk(chunk) {
		t.Error("native MCP name chunk reported change")
	}
	delta := chunk["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
	fn := delta["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "mcp__my_tool" {
		t.Errorf("native MCP name = %v, want mcp__my_tool untouched", fn["name"])
	}
}

// TestToolMapperCounts pins the console MSG/TOOL segments: NewToolMapper
// retains the client message and tool counts from its single body parse
// (Responses input[] counts as messages). Zero value and garbage bodies
// report 0 so the console omits the segments.
func TestToolMapperCounts(t *testing.T) {
	chat := NewToolMapper([]byte(`{"model":"m","messages":[{"role":"u"},{"role":"a"},{"role":"u"}],"tools":[{"function":{"name":"a"}},{"function":{"name":"b"}}]}`))
	if chat.MsgCount() != 3 {
		t.Errorf("chat msgs = %d, want 3", chat.MsgCount())
	}
	if chat.ToolCount() != 2 {
		t.Errorf("chat tools = %d, want 2", chat.ToolCount())
	}
	resp := NewToolMapper([]byte(`{"model":"m","input":[{"role":"u"},{"role":"u"}],"tools":[]}`))
	if resp.MsgCount() != 2 {
		t.Errorf("responses msgs = %d, want 2 (input[])", resp.MsgCount())
	}
	if resp.ToolCount() != 0 {
		t.Errorf("responses tools = %d, want 0", resp.ToolCount())
	}
	var zero ToolMapper
	if zero.MsgCount() != 0 || zero.ToolCount() != 0 {
		t.Error("zero mapper counts nonzero")
	}
	bad := NewToolMapper([]byte(`not json`))
	if bad.MsgCount() != 0 || bad.ToolCount() != 0 {
		t.Error("garbage body counts nonzero")
	}
}

// TestHarnessToolsetsWireRoundTrip verifies that the real-world toolsets of
// the major AI coding agents (Claude Code, Hermes, OMP, OpenCode, Pi, Codex,
// and Cursor) reach the wire with grammar-legal, unique tool names and
// restore every client tool name byte-for-byte downstream.
func TestHarnessToolsetsWireRoundTrip(t *testing.T) {
	// clientToolDef is the harness-row shape; aliased to the shared
	// universalClientTool so this test runs the same ingress→egress
	// simulation as the universal matrix.
	type clientToolDef = universalClientTool
	harnesses := []struct {
		name  string
		tools []clientToolDef
	}{
		{
			name: "Claude Code",
			tools: []clientToolDef{
				{"Bash", map[string]any{"command": "string"}},
				{"Read", map[string]any{"file_path": "string"}},
				{"Edit", map[string]any{"file_path": "string", "old_string": "string", "new_string": "string"}},
				{"Write", map[string]any{"file_path": "string", "content": "string"}},
				{"Glob", map[string]any{"pattern": "string", "path": "string"}},
				{"Grep", map[string]any{"pattern": "string", "path": "string"}},
				{"Agent", map[string]any{"prompt": "string"}},
				{"AskUserQuestion", map[string]any{"question": "string"}},
				{"Task", map[string]any{"description": "string"}},
				{"Skill", map[string]any{"skill": "string"}},
				{"KillShell", map[string]any{"shell_id": "string"}},
				{"BashOutput", map[string]any{"shell_id": "string"}},
				{"SlashCommand", map[string]any{"command": "string"}},
				{"EnterPlanMode", map[string]any{}},
				{"ExitPlanMode", map[string]any{}},
				{"TodoWrite", map[string]any{"todos": "array"}},
				{"WebFetch", map[string]any{"url": "string"}},
				{"WebSearch", map[string]any{"query": "string"}},
			},
		},
		{
			name: "Hermes",
			tools: []clientToolDef{
				{"terminal", map[string]any{"command": "string"}},
				{"web_extract", map[string]any{"url": "string"}},
				{"patch", map[string]any{"path": "string", "patch": "string"}},
				{"todo_list", map[string]any{"action": "string"}},
				{"skills_list", map[string]any{}},
				{"skill_view", map[string]any{"name": "string"}},
				{"skill_manage", map[string]any{"action": "string"}},
				{"clarify", map[string]any{"question": "string"}},
			},
		},
		{
			name: "OMP",
			tools: []clientToolDef{
				{"bash", map[string]any{"command": "string"}},
				{"read", map[string]any{"path": "string"}},
				{"edit", map[string]any{"path": "string", "input": "string"}},
				{"write", map[string]any{"path": "string", "content": "string"}},
				{"grep", map[string]any{"pattern": "string"}},
				{"glob", map[string]any{"pattern": "string"}},
				{"task", map[string]any{"task": "string"}},
				{"eval", map[string]any{"code": "string"}},
				{"todo", map[string]any{"action": "string"}},
			},
		},
		{
			name: "OpenCode",
			tools: []clientToolDef{
				{"execute_bash", map[string]any{"command": "string"}},
				{"fuzzy_search", map[string]any{"query": "string"}},
				{"list_dir", map[string]any{"path": "string"}},
				{"websearch", map[string]any{"query": "string"}},
				{"webfetch", map[string]any{"url": "string"}},
				{"todowrite", map[string]any{"todos": "array"}},
				{"todoread", map[string]any{}},
			},
		},
		{
			name: "Pi",
			tools: []clientToolDef{
				{"powershell", map[string]any{"command": "string"}},
				{"read", map[string]any{"path": "string"}},
				{"edit", map[string]any{"path": "string"}},
				{"write", map[string]any{"path": "string"}},
				{"find", map[string]any{"pattern": "string"}},
				{"bash", map[string]any{"command": "string"}},
			},
		},
		{
			name: "Codex",
			tools: []clientToolDef{
				{"exec_command", map[string]any{"cmd": "string"}},
				{"write_stdin", map[string]any{"data": "string"}},
				{"request_user_input", map[string]any{"prompt": "string"}},
				{"container_exec", map[string]any{"command": "string"}},
				{"shell", map[string]any{"command": "string"}},
			},
		},
		{
			name: "Cursor",
			tools: []clientToolDef{
				{"Shell", map[string]any{"command": "string"}},
				{"StrReplace", map[string]any{"path": "string", "old": "string", "new": "string"}},
				{"AskQuestion", map[string]any{"text": "string"}},
				{"ReadLints", map[string]any{"paths": "array"}},
				{"Delete", map[string]any{"path": "string"}},
			},
		},
	}
	for _, h := range harnesses {
		t.Run(h.name, func(t *testing.T) {
			assertHarnessWireClean(t, h.name, h.tools)
		})
	}
}
