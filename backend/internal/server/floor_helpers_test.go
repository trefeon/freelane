package server_test

// Shared floor-only wire helpers for the OMP-family conformance tests. The
// floor-only fanout suites (floor_fanout/floor_only) died with the pooled
// transport; these helpers survive because the phase3 conformance tests still
// pin the floor-only upstream wire on the lane path.

import (
	"encoding/json"
	"strings"
	"testing"

	"freelane/backend/internal/testutil"
)

// ompFloorTools declares three OMP-signature tools (bash + read with the OMP
// `i` key, eval) so the request classifies as the OMP family and the wire
// goes floor-only.
func ompFloorTools() string {
	return `[{"type":"function","function":{"name":"bash","description":"Run","parameters":{"type":"object","properties":{"command":{"type":"string"},"i":{"type":"string"}},"required":["command","i"]}}},` +
		`{"type":"function","function":{"name":"read","description":"Read","parameters":{"type":"object","properties":{"path":{"type":"string"},"i":{"type":"string"}},"required":["path","i"]}}},` +
		`{"type":"function","function":{"name":"eval","description":"Eval","parameters":{"type":"object","properties":{"language":{"type":"string"},"code":{"type":"string"}}}}}]`
}

// anthropicFloorTools declares the same OMP family in the Anthropic tool
// shape (input_schema), so /v1/messages requests classify floor-only too.
func anthropicFloorTools() string {
	mk := func(name string) string {
		return `{"name":"` + name + `","description":"` + name + ` tool","input_schema":{"type":"object","properties":{}}}`
	}
	return `[` + mk("read") + `,` + mk("eval") + `,` + mk("learn") + `]`
}

// responsesFloorTools declares the OMP family in the flat Responses tool
// shape.
func responsesFloorTools() string {
	mk := func(name string) string {
		return `{"type":"function","name":"` + name + `","description":"` + name + ` tool","parameters":{"type":"object","properties":{}}}`
	}
	return `[` + mk("read") + `,` + mk("eval") + `,` + mk("learn") + `]`
}

// assertFloorOnlyWire pins the floor-only upstream wire: the client's rider
// defs are replaced by the canonical floor schemas, no virtualized mcp__ name
// leaks, and the tool count is the 16 canonical defs + the end_turn/decide
// pins.
func assertFloorOnlyWire(t *testing.T, mock *testutil.MockLane) {
	t.Helper()
	recorded := mock.LastChatBody()
	if strings.Contains(recorded, "mcp__") {
		t.Errorf("floor-only wire carries virtualized rider: %s", truncate(recorded, 300))
	}
	if !strings.Contains(recorded, `"process_type"`) {
		t.Error("wire missing canonical run_terminal_command schema")
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(recorded), &body); err != nil {
		t.Fatalf("lane body not JSON: %v", err)
	}
	tools, _ := body["tools"].([]any)
	// 16 canonical + end_turn + decide: the lane wire is the convert layer's
	// floor output verbatim (convert/toolmap_corpus_test.go pins the same 18).
	// The pooled path's upstream topUp dropped the decide pin for the Freebuff
	// gate; no lane has that pass, so 18 is the floor contract here.
	if len(tools) != 18 {
		t.Errorf("wire tools = %d, want 18 (16 floor + end_turn + decide)", len(tools))
	}
}
