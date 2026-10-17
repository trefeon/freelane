package gateway_test

// End-to-end tool-name wire mapping through the handler: the client's own
// tool name is legalized on the request leg (NormalizeRequestMappedOpts via
// handleChat) and every response leg must map the wire name back before the
// client sees it.

import (
	"net/http"
	"strings"
	"testing"

	"freelane/app/internal/convert"
	"freelane/app/internal/testutil"
)

// TestChatToolNameRoundTrip drives the whole handler: the client declares a
// tool name the upstream wire grammar cannot carry ("web.run"), the wire
// body must carry the legalized name, the mock answers (SSE) with a native
// tool call under that wire name, and the client's stream must carry its
// own declared name back — never the legalized spelling.
func TestChatToolNameRoundTrip(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	wire := convert.LegalizeWireName("web.run")
	// The mock echoes the legalized name it was shown, like a real upstream
	// repeating the request's tool names back in its delta.tool_calls.
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-tn", 20,
		`"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_tn","type":"function","function":{"name":"`+wire+`","arguments":"{\"query\":\"x\"}"}}]},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-tn", 20, `"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]`)) +
		"data: [DONE]\n\n"
	ts, _ := newTestServer(t, mock)

	req := `{"model":"` + modelA + `","stream":true,` +
		`"messages":[{"role":"user","content":"search something"}],` +
		`"tools":[{"type":"function","function":{"name":"web.run","description":"Search the web",` +
		`"parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}}]}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(req), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}

	// The upstream wire body carries the legalized name and never the
	// client's illegal spelling anywhere in the tools array.
	recorded := mock.LastChatBody()
	if !strings.Contains(recorded, `"name":"`+wire+`"`) {
		t.Errorf("upstream body did not carry the legalized wire name: %s", truncate(recorded, 500))
	}
	if strings.Contains(recorded, "web.run") {
		t.Errorf("upstream body leaked the client tool name web.run: %s", truncate(recorded, 500))
	}

	// The client's stream carries its own declared name and never the wire
	// name.
	out := string(data)
	if !strings.Contains(out, `"name":"web.run"`) {
		t.Errorf("client response did not restore the declared tool name: %s", truncate(out, 500))
	}
	if strings.Contains(out, wire) {
		t.Errorf("client response leaked the legalized wire name: %s", truncate(out, 500))
	}
}

// TestChatJSONToolNameRoundTrip is the non-streaming mirror: the JSON leg
// (relayJSON's finish alignment) must run the same client tool-name restore
// before it reads the delivered tool_calls, so the assembled completion
// carries the client's own name — never the legalized wire spelling.
func TestChatJSONToolNameRoundTrip(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	wire := convert.LegalizeWireName("web.run")
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-tj", 21,
		`"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_tj","type":"function","function":{"name":"`+wire+`","arguments":"{\"query\":\"x\"}"}}]},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-tj", 21, `"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]`)) +
		"data: [DONE]\n\n"
	ts, _ := newTestServer(t, mock)

	req := `{"model":"` + modelA + `","stream":false,` +
		`"messages":[{"role":"user","content":"search something"}],` +
		`"tools":[{"type":"function","function":{"name":"web.run","description":"Search the web",` +
		`"parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}}]}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(req), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if recorded := mock.LastChatBody(); strings.Contains(recorded, "web.run") {
		t.Errorf("upstream body leaked the client tool name web.run: %s", truncate(recorded, 500))
	}
	out := string(data)
	if !strings.Contains(out, `"name":"web.run"`) {
		t.Errorf("JSON completion did not restore the declared tool name: %s", truncate(out, 500))
	}
	if strings.Contains(out, wire) {
		t.Errorf("JSON completion leaked the legalized wire name: %s", truncate(out, 500))
	}
}
