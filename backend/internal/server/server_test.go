package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"freelane/backend/internal/config"
	"freelane/backend/internal/lanes"
	"freelane/backend/internal/server"
	"freelane/backend/internal/store"
	"freelane/backend/internal/testutil"
)

// modelA is the id the shared harness lane serves for surface tests; every
// test that does not care which lane carries the turn sends it.
const modelA = "deepseek/deepseek-v4-flash"

// newTestServer wires the real stack - a mock keyless lane, the playground
// registry over it, and the server - behind one httptest server.
func newTestServer(t *testing.T, apiKeys []string, mocks ...*testutil.MockLane) (*httptest.Server, *lanes.Registry) {
	return newTestServerCfg(t, apiKeys, nil, mocks...)
}

// newTestServerCfg is newTestServer with a config mutation hook (e.g.
// enabling TRANSIENT_RETRIES for retry/metrics tests).
func newTestServerCfg(t *testing.T, apiKeys []string, mut func(*config.Config), mocks ...*testutil.MockLane) (*httptest.Server, *lanes.Registry) {
	t.Helper()
	// The shared stack defaults AdminToken unset (open mode) so
	// dashboard/auth tests control it; the convenience wrappers pin the
	// production default like the old fixtures did.
	mut = chainMut(func(c *config.Config) { c.AdminToken = config.DefaultAdminToken }, mut)
	srv, reg := server.NewTestServerStack(t, apiKeys, mocks, mut, nil, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, reg
}

// newStoreBackedServer is newTestServerCfg plus a temp settings store
// (unified-store): settings mutations persist overlay rows behind the WAL
// spill instead of touching .env. It returns the server (for
// FlushSettingsSpill before row assertions) and the store handle (for direct
// row reads). Server.Close drains the spill and releases the store; both
// cleanups are registered.
func newStoreBackedServer(t *testing.T, apiKeys []string, mut func(*config.Config), mocks ...*testutil.MockLane) (*httptest.Server, *lanes.Registry, *server.Server, *store.Store) {
	t.Helper()
	t.Chdir(testutil.TempDir(t))
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "settings.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	mut = chainMut(func(c *config.Config) { c.AdminToken = config.DefaultAdminToken }, mut)
	srv, reg := server.NewTestServerStack(t, apiKeys, mocks, mut, nil, nil, server.WithHistory(st))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { _ = srv.Close() })
	return ts, reg, srv, st
}

func chatBody(model string) []byte {
	return []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"ping"}],"stream":true}`)
}

// testClient bounds every doJSON request: a handler regression that hangs
// (e.g. an unbounded retry loop) fails the request in 30s instead of hanging
// the whole suite until the go-test timeout.
var testClient = &http.Client{Timeout: 30 * time.Second}

// doJSON performs one request and returns the response plus its full body.
func doJSON(t *testing.T, method, url string, body []byte, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := testClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

// eventually polls cond until it holds or the deadline passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// chunk renders one OpenAI-style SSE chat chunk with the shared id/model.
func chunk(id string, created int64, payload string) string {
	return `{"id":"` + id + `","object":"chat.completion.chunk","created":` +
		fmt.Sprintf("%d", created) + `,"model":"` + modelA + `",` + payload + `}`
}

// errorCode extracts the OpenAI error.code from a response body.
func errorCode(t *testing.T, data []byte) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("body is not the OpenAI error shape: %v: %s", err, data)
	}
	return body.Error.Code
}

// writeRawJSON writes a pre-formatted JSON body (the mock's writeJSON helper
// is unexported; scripted ChatHandler/SessionHandler tests write raw bodies).
func writeRawJSON(w http.ResponseWriter, status int, raw string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, raw)
}

func TestChatStream(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	chunks := []string{
		chunk("chatcmpl-s1", 100, `"choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]`),
		chunk("chatcmpl-s1", 100, `"choices":[{"index":0,"delta":{"content":" world"},"finish_reason":null}]`),
		chunk("chatcmpl-s1", 100, `"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]`),
	}
	for _, c := range chunks {
		mock.ChatBody += testutil.SSEEvent(c)
	}
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody(modelA), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	body := string(data)
	for _, want := range []string{`"content":"Hello"`, `"content":" world"`, `"finish_reason":"stop"`} {
		if !strings.Contains(body, want) {
			t.Errorf("stream missing %s: %s", want, body)
		}
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Errorf("stream must end with [DONE]: %q", body)
	}

	// Envelope assertions on the recorded lane request.
	if len(mock.RecordedChatHeaders) != 1 {
		t.Fatalf("lane chat calls = %d, want 1", len(mock.RecordedChatHeaders))
	}
	h := mock.RecordedChatHeaders[0]
	// A keyless lane carries no credential and no vendor envelope headers.
	if got := h.Get("Authorization"); got != "" {
		t.Errorf("Authorization = %q on the lane POST, want absent (keyless)", got)
	}
	if got := h.Get("x-freebuff-model"); got != "" {
		t.Errorf("x-freebuff-model = %q on the chat POST, want absent (#106)", got)
	}
	if got := h.Get("x-freebuff-instance-id"); got != "" {
		t.Errorf("x-freebuff-instance-id = %q on the chat POST, want absent (#106)", got)
	}
	recorded := mock.RecordedChatBodies[0]
	// The lane carries the converted OpenAI body only: the pooled envelope
	// (codebuff_metadata, run ids, client ids) died with the pooled
	// transport.
	if strings.Contains(recorded, "codebuff_metadata") {
		t.Errorf("lane body carries the pooled envelope: %s", recorded)
	}
	for _, want := range []string{`"model":"` + modelA + `"`, `"stream":true`, `"messages"`} {
		if !strings.Contains(recorded, want) {
			t.Errorf("upstream body missing %s: %s", want, recorded)
		}
	}
}

func TestChatNonStream(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-n1", 101, `"choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-n1", 101, `"choices":[{"index":0,"delta":{"content":" world"},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-n1", 101, `"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\""}}]},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-n1", 101, `"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"Paris\"}"}}]},"finish_reason":null}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-n1", 101, `"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]`)) +
		testutil.SSEEvent(chunk("chatcmpl-n1", 101, `"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}`))
	ts, _ := newTestServer(t, nil, mock)

	req := `{"model":"` + modelA + `","messages":[{"role":"user","content":"hi"}],"stream":false}`
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(req), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var out struct {
		Object  string `json:"object"`
		Model   string `json:"model"`
		Created int64  `json:"created"`
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, data)
	}
	if out.Object != "chat.completion" {
		t.Errorf("object = %q, want chat.completion", out.Object)
	}
	if out.Model != modelA {
		t.Errorf("model = %q, want %q", out.Model, modelA)
	}
	if out.Created != 101 {
		t.Errorf("created = %d, want 101", out.Created)
	}
	if len(out.Choices) != 1 {
		t.Fatalf("choices = %d, want 1", len(out.Choices))
	}
	choice := out.Choices[0]
	if choice.Message.Content != "Hello world" {
		t.Errorf("content = %q, want stitched \"Hello world\"", choice.Message.Content)
	}
	if choice.FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want stop", choice.FinishReason)
	}
	if len(choice.Message.ToolCalls) != 1 {
		t.Fatalf("tool_calls = %d, want 1", len(choice.Message.ToolCalls))
	}
	tc := choice.Message.ToolCalls[0]
	if tc.ID != "call_1" || tc.Type != "function" || tc.Function.Name != "get_weather" {
		t.Errorf("tool call = %+v, want call_1/function/get_weather", tc)
	}
	if tc.Function.Arguments != `{"city":"Paris"}` {
		t.Errorf("stitched arguments = %q, want %q", tc.Function.Arguments, `{"city":"Paris"}`)
	}
	if out.Usage.TotalTokens != 30 || out.Usage.PromptTokens != 10 || out.Usage.CompletionTokens != 20 {
		t.Errorf("usage = %+v, want 10/20/30", out.Usage)
	}
}

func TestClientAbortPropagates(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	chatSeen := make(chan struct{})
	mock.ChatHandler = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-chatSeen:
		default:
			close(chatSeen)
		}
		select {
		case <-r.Context().Done():
			mock.AbortDetected.Store(true)
		case <-time.After(30 * time.Second):
		}
	}
	ts, _ := newTestServer(t, nil, mock)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(chatBody(modelA)))
	if err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		errCh <- err
	}()

	select {
	case <-chatSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream never saw the chat request")
	}

	cancel()
	eventually(t, "upstream abort detection", func() bool {
		return mock.AbortDetected.Load()
	})
	<-errCh
}

// chainMut composes config mutation hooks (issue #256): the first, then the
// second — nil-safe.
func chainMut(first, second func(*config.Config)) func(*config.Config) {
	return func(c *config.Config) {
		if first != nil {
			first(c)
		}
		if second != nil {
			second(c)
		}
	}
}
