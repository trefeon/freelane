package server_test

// Behavioral guard for the client-tools wire contract (Freebuff-removal S2):
// a lane request carrying OMP-signature tools (bash + read with the OMP `i`
// parameter, eval — the shapes the deleted floor helpers pinned) must forward
// the client's OWN tool definitions untouched. No 16-tool floor replacement,
// no end_turn/decide injection, no renaming: whatever the client declared is
// what the model sees.

import (
	"encoding/json"
	"freelane/backend/internal/lanewire/testmock"
	"freelane/backend/internal/testutil"
	"io"
	"net/http"
	"strings"
	"testing"
)

// ompSignatureTools declares the OMP toolset the deleted floor reduction used
// to rewrite: bash and read carry the OMP `i` (intent) parameter, eval is a
// name no other harness declares.
func ompSignatureTools() string {
	return `[{"type":"function","function":{"name":"bash","description":"Run a command","parameters":{"type":"object","properties":{"command":{"type":"string"},"i":{"type":"string"}},"required":["command","i"]}}},` +
		`{"type":"function","function":{"name":"read","description":"Read a file","parameters":{"type":"object","properties":{"path":{"type":"string"},"i":{"type":"string"}},"required":["path"]}}},` +
		`{"type":"function","function":{"name":"eval","description":"Evaluate code","parameters":{"type":"object","properties":{"language":{"type":"string"},"code":{"type":"string"}}}}}]`
}

// laneToolsWireTurn serves one upstream text turn (non-streaming relay).
func laneToolsWireTurn(w http.ResponseWriter, id string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, testutil.SSEEvent(chunk(id, 1,
		`"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]`)))
	_, _ = io.WriteString(w, testutil.SSEEvent(chunk(id, 1,
		`"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}`)))
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func TestLaneForwardsClientToolsUntouched(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatHandler = func(w http.ResponseWriter, r *http.Request) { laneToolsWireTurn(w, "cmpl-s2t1") }
	ts, _ := newTestServer(t, nil, mock)

	body := `{"model":"` + modelA + `","messages":[{"role":"user","content":"go"}],"stream":false,"tools":` + ompSignatureTools() + `}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(body), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}

	recorded := mock.LastChatBody()
	var sent map[string]any
	if err := json.Unmarshal([]byte(recorded), &sent); err != nil {
		t.Fatalf("lane body not JSON: %v", err)
	}
	tools, _ := sent["tools"].([]any)
	if len(tools) != 3 {
		t.Fatalf("wire tools = %d, want the client's own 3 (no floor, no injection): %s", len(tools), truncate(recorded, 400))
	}
	var names []string
	for _, raw := range tools {
		tm, _ := raw.(map[string]any)
		fn, _ := tm["function"].(map[string]any)
		name, _ := fn["name"].(string)
		names = append(names, name)
	}
	for i, want := range []string{"bash", "read", "eval"} {
		if names[i] != want {
			t.Errorf("wire tool[%d] = %q, want %q (client names, client order)", i, names[i], want)
		}
	}
	// The OMP `i` parameter rides verbatim: the definition is the client's,
	// not a substituted canonical one.
	if !strings.Contains(recorded, `"i":{"type":"string"}`) {
		t.Errorf("OMP `i` parameter missing from the wire: %s", truncate(recorded, 400))
	}
	// No vendor-gate artifacts: no injected pseudo-tools, no floor names, no
	// virtualization of the client's legal names.
	for _, banned := range []string{"end_turn", "decide", "run_terminal_command", "read_files", "mcp__"} {
		if strings.Contains(recorded, banned) {
			t.Errorf("wire carries %q (vendor-gate artifact): %s", banned, truncate(recorded, 400))
		}
	}
}

// TestLaneClientDeclaredEndTurnSurvivesTheRelay pins the other half of the
// injection removal: a client that literally declares a tool named `end_turn`
// gets its call relayed. The deleted strip would have eaten it as if it were
// the proxy-injected pseudo-tool.
func TestLaneClientDeclaredEndTurnSurvivesTheRelay(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatHandler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, testutil.SSEEvent(`{"id":"cmpl-s2t2","object":"chat.completion.chunk","created":1,"model":"`+modelA+`","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_et1","type":"function","function":{"name":"end_turn","arguments":"{}"}}]},"finish_reason":null}]}`))
		_, _ = io.WriteString(w, testutil.SSEEvent(`{"id":"cmpl-s2t2","object":"chat.completion.chunk","created":1,"model":"`+modelA+`","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}
	ts, _ := newTestServer(t, nil, mock)

	body := `{"model":"` + modelA + `","messages":[{"role":"user","content":"go"}],"stream":true,"tools":[{"type":"function","function":{"name":"end_turn","description":"Client's own end_turn","parameters":{"type":"object"}}}]}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(body), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}
	sse := string(data)
	if !strings.Contains(sse, `"name":"end_turn"`) {
		t.Errorf("client-declared end_turn call was stripped from the relay: %s", truncate(sse, 400))
	}
	if !strings.Contains(sse, `"finish_reason":"tool_calls"`) {
		t.Errorf("finish_reason not tool_calls after a real end_turn call: %s", truncate(sse, 400))
	}
}

// TestLaneResponseModelEchoesClientRequestedID pins the response-leg model
// field: the client sees the id IT asked for (the namespaced id here), while
// X-Freelane-Served-Model keeps the lane's own upstream id as the truth
// channel.
func TestLaneResponseModelEchoesClientRequestedID(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)
	ts := newLaneServer(t, newLaneRegistry(t, laneMock))

	t.Run("stream", func(t *testing.T) {
		resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", laneChatBody(laneModelID), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
		}
		if !strings.Contains(string(data), `"model":"`+laneModelID+`"`) {
			t.Errorf("stream body does not carry the requested id %q: %s", laneModelID, truncate(string(data), 400))
		}
		if strings.Contains(string(data), `"model":"`+laneModelUpstream+`"`) {
			t.Errorf("stream body leaked the upstream id %q: %s", laneModelUpstream, truncate(string(data), 400))
		}
		if got := resp.Header.Get("X-Freelane-Served-Model"); got != laneModelUpstream {
			t.Errorf("served-model header = %q, want the upstream id %q", got, laneModelUpstream)
		}
	})

	t.Run("non-stream", func(t *testing.T) {
		body := []byte(`{"model":"` + laneModelID + `","messages":[{"role":"user","content":"ping"}],"stream":false}`)
		resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", body, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
		}
		var out struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("unmarshal completion: %v", err)
		}
		if out.Model != laneModelID {
			t.Errorf("completion model = %q, want the requested id %q", out.Model, laneModelID)
		}
		if got := resp.Header.Get("X-Freelane-Served-Model"); got != laneModelUpstream {
			t.Errorf("served-model header = %q, want the upstream id %q", got, laneModelUpstream)
		}
	})
}
