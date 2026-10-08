package server_test

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/testutil"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Floor-only (OMP) streaming fan-out on the Anthropic and Responses relays.
// The relays withhold ruled (CLI-shaped) argument fragments and inject the
// OMP-shaped whole — fan-out included — at the block/item terminal, mirroring
// the chat relay's withhold+flush. Before this, streaming Anthropic/Responses
// turns relayed raw CLI fragments live and multi-path reads never expanded.

// streamSSEFrames parses an SSE body into ordered (event, data) pairs.
func streamSSEFrames(t *testing.T, body string) []struct {
	event string
	data  map[string]any
} {
	t.Helper()
	var out []struct {
		event string
		data  map[string]any
	}
	curEvent := ""
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(line, "event:"):
			curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			jsonStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if jsonStr == "[DONE]" || !strings.HasPrefix(jsonStr, "{") {
				curEvent = ""
				continue
			}
			var dm map[string]any
			if err := json.Unmarshal([]byte(jsonStr), &dm); err != nil {
				t.Fatalf("invalid SSE data line %q: %v", jsonStr, err)
			}
			out = append(out, struct {
				event string
				data  map[string]any
			}{event: curEvent, data: dm})
			curEvent = ""
		}
	}
	return out
}

// fanFragStream writes one upstream chat turn whose single tool call streams
// the given name/args, with the arguments deliberately split across two
// fragments plus the terminal chunk.
func fanFragStream(name, frag1, frag2, id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, testutil.SSEEvent(chunk("cmpl-fan-s", 1,
			`"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"`+id+`","type":"function","function":{"name":"`+name+`","arguments":`+strconv.Quote(frag1)+`}}]},"finish_reason":null}]`)))
		_, _ = io.WriteString(w, testutil.SSEEvent(chunk("cmpl-fan-s", 1,
			`"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":`+strconv.Quote(frag2)+`}}]},"finish_reason":null}]`)))
		_, _ = io.WriteString(w, testutil.SSEEvent(chunk("cmpl-fan-s", 1,
			`"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":60,"completion_tokens":20,"total_tokens":80}`)))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}
}

// anthropicStreamToolBlocks reduces the relayed Anthropic event stream to
// tool_use blocks: content_block_start identity per block index plus the
// concatenated input_json_delta bytes, preserving start order.
type anthropicStreamBlock struct {
	index int
	id    string
	name  string
	args  string
}

func anthropicStreamToolBlocks(t *testing.T, body string) []anthropicStreamBlock {
	t.Helper()
	frames := streamSSEFrames(t, body)
	var order []anthropicStreamBlock
	byIndex := map[int]int{} // block index -> position in order
	for _, f := range frames {
		switch f.event {
		case "content_block_start":
			cb, _ := f.data["content_block"].(map[string]any)
			if cb == nil || cb["type"] != "tool_use" {
				continue
			}
			idx := 0
			if n, ok := f.data["index"].(float64); ok {
				idx = int(n)
			}
			byIndex[idx] = len(order)
			order = append(order, anthropicStreamBlock{
				index: idx,
				id:    stringValueOf(cb["id"]),
				name:  stringValueOf(cb["name"]),
			})
		case "content_block_delta":
			delta, _ := f.data["delta"].(map[string]any)
			if delta == nil || delta["type"] != "input_json_delta" {
				continue
			}
			idx := 0
			if n, ok := f.data["index"].(float64); ok {
				idx = int(n)
			}
			pos, ok := byIndex[idx]
			if !ok {
				t.Errorf("input_json_delta for index %d with no preceding content_block_start", idx)
				continue
			}
			order[pos].args += stringValueOf(delta["partial_json"])
		}
	}
	return order
}

func stringValueOf(v any) string {
	s, _ := v.(string)
	return s
}

func TestFloorOnlyAnthropicStreamFanout(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	mock := testutil.NewMock()
	defer mock.Close()
	// Wire read_files with two paths, arguments split across fragments.
	mock.ChatHandler = fanFragStream("read_files", fanFrag1, fanFrag2, "call_s1")
	ts, _ := newTestServer(t, nil, mock)
	body := `{"model":"` + modelA + `","max_tokens":100,"messages":[{"role":"user","content":"read two"}],` +
		`"tools":` + anthropicFloorTools() + `,"stream":true}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/messages", []byte(body),
		map[string]string{"Content-Type": "application/json", "anthropic-version": "2023-06-01"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}
	blocks := anthropicStreamToolBlocks(t, string(data))
	if len(blocks) != 2 {
		t.Fatalf("tool_use blocks = %d, want 2 (fan-out): %s", len(blocks), truncate(string(data), 600))
	}
	for i, wantPath := range []string{"a.go", "b.go"} {
		if blocks[i].name != "read" {
			t.Errorf("block[%d] name = %q, want read", i, blocks[i].name)
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(blocks[i].args), &args); err != nil {
			t.Fatalf("block[%d] args %q not JSON: %v", i, blocks[i].args, err)
		}
		if args["path"] != wantPath || len(args) != 1 {
			t.Errorf("block[%d] args = %v, want {path:%s}", i, args, wantPath)
		}
	}
	if blocks[0].id == blocks[1].id {
		t.Errorf("fan-out blocks share id %q (must be unique for result echo)", blocks[0].id)
	}
	if blocks[0].id != "call_s1" || blocks[1].id != "call_s1-fanout-1" {
		t.Errorf("block ids = %q,%q, want call_s1,call_s1-fanout-1", blocks[0].id, blocks[1].id)
	}
	if blocks[0].index == blocks[1].index {
		t.Errorf("fan-out blocks share content block index %d (must be distinct)", blocks[0].index)
	}
	// Withholding must not lose the tool-call turn signal.
	for _, f := range streamSSEFrames(t, string(data)) {
		if f.event == "message_delta" {
			delta, _ := f.data["delta"].(map[string]any)
			if delta == nil || delta["stop_reason"] != "tool_use" {
				t.Errorf("message_delta stop_reason = %v, want tool_use", delta["stop_reason"])
			}
		}
	}
	assertNoCLIArgsLeak(t, string(data))
	// Strict sequential block lifecycle: every started block stops.
	assertAnthropicBlocksClosed(t, string(data), len(blocks))
}

func TestFloorOnlyAnthropicStreamSingleReshape(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	mock := testutil.NewMock()
	defer mock.Close()
	// One path: the reshape stays 1:1 (no fan-out), args still withheld.
	mock.ChatHandler = fanFragStream("read_files", `{"paths":["a.go"`, `]}`, "call_one")
	ts, _ := newTestServer(t, nil, mock)
	body := `{"model":"` + modelA + `","max_tokens":100,"messages":[{"role":"user","content":"read"}],` +
		`"tools":` + anthropicFloorTools() + `,"stream":true}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/messages", []byte(body),
		map[string]string{"Content-Type": "application/json", "anthropic-version": "2023-06-01"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}
	blocks := anthropicStreamToolBlocks(t, string(data))
	if len(blocks) != 1 {
		t.Fatalf("tool_use blocks = %d, want 1 (single path stays 1:1)", len(blocks))
	}
	if blocks[0].name != "read" {
		t.Errorf("block name = %q, want read", blocks[0].name)
	}
	if blocks[0].args != `{"path":"a.go"}` {
		t.Errorf("block args = %q, want OMP read shape", blocks[0].args)
	}
	assertNoCLIArgsLeak(t, string(data))
}

func TestFloorOnlyResponsesStreamFanout(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ChatHandler = fanFragStream("read_files", fanFrag1, fanFrag2, "call_rs1")
	ts, _ := newTestServer(t, nil, mock)
	body := `{"model":"` + modelA + `","input":[{"role":"user","content":[{"type":"input_text","text":"read two"}]}],` +
		`"tools":` + responsesFloorTools() + `,"stream":true}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/responses", []byte(body), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, truncate(string(data), 300))
	}
	// The terminal done events carry the OMP-shaped whole per call.
	var calls []map[string]any
	var finalOutput []any
	for _, f := range streamSSEFrames(t, string(data)) {
		if f.event == "response.output_item.done" {
			item, _ := f.data["item"].(map[string]any)
			if item != nil && item["type"] == "function_call" {
				calls = append(calls, item)
			}
		}
		if f.event == "response.completed" {
			if respObj, ok := f.data["response"].(map[string]any); ok {
				finalOutput, _ = respObj["output"].([]any)
			}
		}
	}
	if len(calls) != 2 {
		t.Fatalf("function_call items = %d, want 2 (fan-out): %s", len(calls), truncate(string(data), 600))
	}
	for i, wantPath := range []string{"a.go", "b.go"} {
		if calls[i]["name"] != "read" {
			t.Errorf("call[%d] name = %v, want read", i, calls[i]["name"])
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(calls[i]["arguments"].(string)), &args); err != nil {
			t.Fatalf("call[%d] arguments %q not JSON: %v", i, calls[i]["arguments"], err)
		}
		if args["path"] != wantPath || len(args) != 1 {
			t.Errorf("call[%d] arguments = %v, want {path:%s}", i, args, wantPath)
		}
	}
	if calls[0]["call_id"] == calls[1]["call_id"] {
		t.Errorf("fan-out calls share call_id %v (must be unique)", calls[0]["call_id"])
	}
	if calls[0]["call_id"] != "call_rs1" || calls[1]["call_id"] != "call_rs1-fanout-1" {
		t.Errorf("call ids = %v,%v, want call_rs1,call_rs1-fanout-1", calls[0]["call_id"], calls[1]["call_id"])
	}
	// The completed response object carries the same two calls.
	var outputCalls int
	for _, o := range finalOutput {
		if om, _ := o.(map[string]any); om != nil && om["type"] == "function_call" {
			outputCalls++
		}
	}
	if outputCalls != 2 {
		t.Errorf("response.output function_call items = %d, want 2", outputCalls)
	}
	assertNoCLIArgsLeak(t, string(data))
}

// assertNoCLIArgsLeak fails when any CLI-only argument key survives into the
// relayed stream (the whole point of the withhold+reshape).
func assertNoCLIArgsLeak(t *testing.T, body string) {
	t.Helper()
	for _, key := range []string{`"paths"`, `"replacements"`, `"oldString"`, `"timeout_seconds"`} {
		if strings.Contains(body, key) {
			t.Errorf("CLI-shaped arg key %s leaked into the relayed stream", key)
		}
	}
}

// assertAnthropicBlocksClosed verifies the sequential block lifecycle: every
// tool_use block that started also stopped (one stop per start).
func assertAnthropicBlocksClosed(t *testing.T, body string, wantBlocks int) {
	t.Helper()
	starts, stops := 0, 0
	for _, f := range streamSSEFrames(t, body) {
		switch f.event {
		case "content_block_start":
			if cb, _ := f.data["content_block"].(map[string]any); cb != nil && cb["type"] == "tool_use" {
				starts++
			}
		case "content_block_stop":
			stops++
		}
	}
	if starts != wantBlocks {
		t.Errorf("tool_use starts = %d, want %d", starts, wantBlocks)
	}
	if stops != starts {
		t.Errorf("content_block_stop = %d, want %d (one per started block)", stops, starts)
	}
}
