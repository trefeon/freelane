// Claim-log bridge tests: pack attribution for the request leg (ClaimLog)
// and the response leg (CallClaim), plus RequestPack classification.
package convert

import (
	"freebuff-proxy/backend/internal/convert/packs"
	"testing"
)

func TestRequestPackNames(t *testing.T) {
	omp := `{"tools":[
		{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"eval","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"learn","parameters":{"type":"object","properties":{}}}}]}`
	if got := RequestPack([]byte(omp)); got != packs.NameOMP {
		t.Fatalf("RequestPack omp = %q", got)
	}
	win := `{"tools":[
		{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"bash","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"powershell","parameters":{"type":"object","properties":{}}}}]}`
	if got := RequestPack([]byte(win)); got != packs.NamePiWindows {
		t.Fatalf("RequestPack pi-windows = %q", got)
	}
	codex := `{"tools":[
		{"type":"function","function":{"name":"exec_command","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{}}}}]}`
	if got := RequestPack([]byte(codex)); got != packs.NameCodex {
		t.Fatalf("RequestPack codex = %q", got)
	}
	custom := `{"tools":[
		{"type":"function","function":{"name":"my_tool","parameters":{"type":"object","properties":{}}}}]}`
	if got := RequestPack([]byte(custom)); got != packs.NameGeneric {
		t.Fatalf("RequestPack generic = %q", got)
	}
	if got := RequestPack([]byte(`{oops`)); got != packs.NameGeneric {
		t.Fatalf("RequestPack invalid = %q", got)
	}
}

func TestClaimLogTiers(t *testing.T) {
	body := `{"tools":[
		{"type":"function","function":{"name":"exec_command","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"apply_patch","parameters":{"type":"object","properties":{}}}},
		{"type":"function","function":{"name":"my_tool","parameters":{"type":"object","properties":{}}}}]}`
	m := NewToolMapper([]byte(body))
	claims := m.ClaimLog()
	if len(claims) != 3 {
		t.Fatalf("claims = %d, want 3", len(claims))
	}
	byClient := map[string]packs.Claim{}
	for _, c := range claims {
		byClient[c.ClientName] = c
	}
	if c := byClient["exec_command"]; c.Tier != packs.TierNative || c.Pack != packs.NameCodex || c.WireName != "run_terminal_command" {
		t.Fatalf("exec_command claim = %+v", c)
	}
	if c := byClient["apply_patch"]; c.Tier != packs.TierPassthrough || c.WireName != "apply_patch" {
		t.Fatalf("apply_patch claim = %+v", c)
	}
	if c := byClient["my_tool"]; c.Tier != packs.TierVirtualized || c.WireName != "mcp__my_tool" {
		t.Fatalf("my_tool claim = %+v", c)
	}
	// Sorted by client name for determinism.
	if claims[0].ClientName >= claims[1].ClientName || claims[1].ClientName >= claims[2].ClientName {
		t.Fatalf("claims unsorted: %v", claims)
	}
}

func TestCallClaimTiers(t *testing.T) {
	m := ToolMapper{family: familyOMP}
	m.RegisterFloorFallbacks()
	if !m.FloorOnly() {
		t.Fatal("literal mapper lost familyOMP")
	}
	c := m.CallClaim("suggest_followups", 2)
	if c.Tier != packs.TierText || c.Index != 2 || c.Pack != packs.NameOMP {
		t.Fatalf("followups claim = %+v", c)
	}
	c = m.CallClaim("read_files", 0)
	if c.Tier != packs.TierReshaped {
		t.Fatalf("read_files claim = %+v", c)
	}
	c = m.CallClaim("custom_nope", 1)
	if c.Tier != packs.TierPassthrough || c.Index != 1 {
		t.Fatalf("unknown claim = %+v", c)
	}
}
