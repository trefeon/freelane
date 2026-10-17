// Ported from backend/internal/convert/ir_test.go (M0 slice 9).

package convert

import (
	"strings"
	"testing"
)

// Unit tests for the surviving IR core (ir.go): surface detection, Decode/Own,
// choice decoding, kind classification, and the loss policy.

func TestDetectSurface(t *testing.T) {
	chat := `{"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"bash"}}]}`
	if got := DetectSurface([]byte(chat)); got != SurfaceChat {
		t.Errorf("chat = %q, want chat", got)
	}
	resp := `{"input":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"bash"}}]}`
	if got := DetectSurface([]byte(resp)); got != SurfaceResponses {
		t.Errorf("responses = %q, want responses", got)
	}
	anth := `{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"bash","input_schema":{"type":"object"}}]}`
	if got := DetectSurface([]byte(anth)); got != SurfaceAnthropic {
		t.Errorf("anthropic = %q, want anthropic", got)
	}
	if got := DetectSurface([]byte(`not json`)); got != SurfaceUnknown {
		t.Errorf("garbage = %q, want unknown", got)
	}
	if got := DetectSurface(nil); got != SurfaceUnknown {
		t.Errorf("nil = %q, want unknown", got)
	}
}

func irFuncTool(name string) string {
	return `{"type":"function","function":{"name":"` + name + `","parameters":{"type":"object"}}}`
}

func TestDecodeOwnKinds(t *testing.T) {
	body := `{"messages":[{"role":"user","content":"hi"}],"tools":[`
	body += irFuncTool("bash") + `,` + irFuncTool("test_tool") + `,` + irFuncTool("web.run") + `]}`
	r := DecodeRequestIR([]byte(body))
	if r.Surface != SurfaceChat {
		t.Errorf("surface = %q, want chat", r.Surface)
	}
	if len(r.Tools) != 3 {
		t.Fatalf("decoded %d tools, want 3", len(r.Tools))
	}
	if r.MsgCount != 1 || r.ToolCount != 3 {
		t.Errorf("counts = %d/%d, want 1/3", r.MsgCount, r.ToolCount)
	}
	r.Own()
	byClient := make(map[string]IRToolDef)
	for _, d := range r.Set.Defs {
		byClient[d.ClientName] = d
	}
	if d := byClient["bash"]; d.WireName != "bash" || d.Kind != KindDirect {
		t.Errorf("bash = %+v, want the legal name verbatim (direct)", d)
	}
	// Unknown-but-legal custom names ride verbatim too: only the wire grammar
	// forces a rename.
	if d := byClient["test_tool"]; d.WireName != "test_tool" || d.Kind != KindDirect {
		t.Errorf("test_tool = %+v, want the legal name verbatim (direct)", d)
	}
	wantWebRun := LegalizeWireName("web.run")
	if d := byClient["web.run"]; d.WireName != wantWebRun || d.Kind != KindVirtual {
		t.Errorf("web.run = %+v, want legalized %q (virtual)", d, wantWebRun)
	}
	if got := r.Set.RestoreName(wantWebRun); got != "web.run" {
		t.Errorf("RestoreName = %q, want web.run", got)
	}
	// Map-first restore matches ToolMapper semantics.
	mapper := NewToolMapper([]byte(body))
	if got := mapper.RestoreName(wantWebRun); got != "web.run" {
		t.Errorf("mapper restores %s to %q, want web.run", wantWebRun, got)
	}
}

func TestOwnFirstWinsDedupe(t *testing.T) {
	// A client that declares the same illegal name twice: the first keeps
	// the legalized wire name, the later virtualizes (the plain
	// virtualization is idempotent, so the counter form keeps the wire
	// unique).
	body := `{"messages":[],"tools":[` + irFuncTool("web.run") + `,` + irFuncTool("web.run") + `]}`
	r := DecodeRequestIR([]byte(body))
	r.Own()
	claimed := LegalizeWireName("web.run")
	if got := r.Set.Reverse[claimed]; got != "web.run" {
		t.Errorf("owner = %q, want web.run", got)
	}
	virt := r.Set.Forward["web.run"]
	if virt != LegalizeWireName("web.run#2") {
		t.Errorf("second claim forward = %q, want %q (dedupe counter form)", virt, LegalizeWireName("web.run#2"))
	}
	if got := r.Set.Reverse[virt]; got != "web.run" {
		t.Errorf("virtual owner = %q, want web.run", got)
	}
	found := false
	for _, d := range r.Diagnostics {
		if d.Code == DiagDedupeVirtual {
			found = true
		}
	}
	if !found {
		t.Error("no ir.dedupe_virtual diagnostic")
	}
}

func TestOwnFirstWinsOwnership(t *testing.T) {
	// Duplicate declarations in both name classes: the first occurrence owns
	// the plain wire name, the later one virtualizes, and both wire names
	// restore to the client's single name. First claimer wins unconditionally
	// (ToUpstream dedupe). Ground truth: TestToolMapperWireNameOwnerRoundTrips.
	orders := []struct {
		client []string
		owners map[string]string
	}{
		{
			[]string{"bash", "bash"},
			map[string]string{"bash": "bash", LegalizeWireName("bash"): "bash"},
		},
		{
			[]string{"web.run", "web.run"},
			map[string]string{LegalizeWireName("web.run"): "web.run", LegalizeWireName("web.run#2"): "web.run"},
		},
	}
	for _, o := range orders {
		body := `{"messages":[],"tools":[` + irFuncTool(o.client[0]) + `,` + irFuncTool(o.client[1]) + `]}`
		r := DecodeRequestIR([]byte(body))
		r.Own()
		for wire, owner := range o.owners {
			if got := r.Set.RestoreName(wire); got != owner {
				t.Errorf("order %v: restore(%s) = %q, want %q", o.client, wire, got, owner)
			}
		}
	}
}

func TestDecodeChoice(t *testing.T) {
	auto := DecodeRequestIR([]byte(`{"messages":[]}`))
	if auto.Choice.Mode != "auto" || !auto.Set.Parallel {
		// Parallel is set by Own; decode alone reports the mode.
		if auto.Choice.Mode != "auto" {
			t.Errorf("absent choice = %q, want auto", auto.Choice.Mode)
		}
	}
	none := DecodeRequestIR([]byte(`{"messages":[],"tool_choice":"none"}`))
	if none.Choice.Mode != "none" {
		t.Errorf("none choice = %q", none.Choice.Mode)
	}
	pinned := DecodeRequestIR([]byte(`{"messages":[],"tools":[` + irFuncTool("web.run") + `],` +
		`"tool_choice":{"type":"function","function":{"name":"web.run"}}}`))
	pinned.Own()
	if pinned.Choice.Mode != "pinned" || pinned.Choice.PinnedClient != "web.run" {
		t.Fatalf("pinned choice = %+v", pinned.Choice)
	}
	if pinned.Set.Choice.PinnedWire != LegalizeWireName("web.run") {
		t.Errorf("pinned wire = %q, want %q", pinned.Set.Choice.PinnedWire, LegalizeWireName("web.run"))
	}
	if pinned.Set.Parallel {
		t.Error("pinned choice must disable parallel")
	}
}

func TestRejectLoss(t *testing.T) {
	warn := []IRDiagnostic{{Code: DiagVirtualize, Severity: SeverityWarning}}
	errDiag := []IRDiagnostic{{Code: DiagDivergence, Severity: SeverityError}}
	if err := RejectLoss(append(warn, errDiag...), LossAllow); err != nil {
		t.Errorf("allow rejects: %v", err)
	}
	if err := RejectLoss(warn, LossSafe); err != nil {
		t.Errorf("safe rejects warnings: %v", err)
	}
	if err := RejectLoss(errDiag, LossSafe); err == nil {
		t.Error("safe passes error-severity loss")
	} else if !strings.Contains(err.Error(), DiagDivergence) {
		t.Errorf("rejection omits code: %v", err)
	}
	if err := RejectLoss(warn, LossStrict); err == nil {
		t.Error("strict passes warnings")
	}
	if err := RejectLoss(nil, LossStrict); err != nil {
		t.Errorf("strict rejects clean turn: %v", err)
	}
}
