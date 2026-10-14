package lanewire_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"freebuff-proxy/backend/internal/lanes"
	"freebuff-proxy/backend/internal/lanewire"
	"freebuff-proxy/backend/internal/lanewire/testmock"
)

const laneModelID = "vendor/model:free"

// mockLane registers a lane backed by the mock server. The base URL is
// loopback, which is the only host a keyless lane may speak plain http to.
func mockLane(t *testing.T, m *testmock.Server) lanes.Lane {
	t.Helper()
	r := lanes.New()
	lane := lanes.Lane{
		ID:         "mocklane",
		BaseURL:    m.URL(),
		ChatPath:   "/chat/completions",
		Auth:       lanes.AuthNone,
		ProbeEvery: time.Minute,
		Models: []lanes.ModelDef{
			{ID: laneModelID, Alias: "mock", Shapes: []lanes.Shape{lanes.ShapeChat}, Streaming: true},
		},
	}
	if err := r.Register(lane); err != nil {
		t.Fatal(err)
	}
	got, ok := r.Lane("mocklane")
	if !ok {
		t.Fatal("lane did not register")
	}
	return got
}

func chatClient(t *testing.T, lane lanes.Lane) *lanewire.Client {
	t.Helper()
	c, err := lanewire.New(lane, lanewire.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func chatReq(stream bool) lanewire.Request {
	return lanewire.Request{
		Model:  laneModelID,
		Body:   []byte(`{"model":"` + laneModelID + `","stream":true}`),
		Stream: stream,
	}
}

const okStream = "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"pong\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: [DONE]\n\n"

// The keyless invariant: the transport has no credential to send. This is the
// assertion that makes "no Authorization" a property of the code rather than
// of review.
func TestChatCompletionsSendsNoAuthorization(t *testing.T) {
	m := testmock.New()
	defer m.Close()
	m.ScriptChatStream("/chat/completions", okStream)

	c := chatClient(t, mockLane(t, m))
	body, err := c.ChatCompletions(context.Background(), chatReq(true))
	if err != nil {
		t.Fatal(err)
	}
	_ = body.Close()

	recorded := m.Requests()
	if len(recorded) != 1 {
		t.Fatalf("mock lane saw %d requests, want 1", len(recorded))
	}
	if recorded[0].Authorization != "" {
		t.Fatalf("lane request carried Authorization %q; a keyless lane must send none", recorded[0].Authorization)
	}
	if recorded[0].Accept != "text/event-stream" {
		t.Errorf("Accept = %q, want text/event-stream for a streaming turn", recorded[0].Accept)
	}
	if recorded[0].UserAgent == "" {
		t.Error("lane request carried no User-Agent")
	}
	if recorded[0].Path != "/chat/completions" {
		t.Errorf("path = %q, want the lane's declared chat path", recorded[0].Path)
	}
	if !strings.Contains(recorded[0].Body, laneModelID) {
		t.Errorf("forwarded body %q does not name the lane's own upstream id", recorded[0].Body)
	}
}

// Even a caller that tries to inject one per request is refused.
func TestPerRequestAuthorizationIsDropped(t *testing.T) {
	m := testmock.New()
	defer m.Close()
	m.ScriptChatStream("/chat/completions", okStream)

	req := chatReq(true)
	req.Headers = map[string]string{"Authorization": "Bearer smuggled", "X-Trace": "abc"}
	c := chatClient(t, mockLane(t, m))
	body, err := c.ChatCompletions(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	_ = body.Close()

	recorded := m.Requests()
	if recorded[0].Authorization != "" {
		t.Fatalf("a per-request Authorization reached the lane: %q", recorded[0].Authorization)
	}
	if recorded[0].Accept != "text/event-stream" {
		t.Error("unrelated per-request headers were dropped along with Authorization")
	}
}

func TestNewRejectsAStaticAuthorizationHeader(t *testing.T) {
	lane := mockLane(t, testmock.New())
	if _, err := lanewire.New(lane, lanewire.Options{Headers: map[string]string{"authorization": "Bearer x"}}); err == nil {
		t.Fatal("New accepted a static Authorization header; a keyless lane is unauthenticated by definition")
	}
}

func TestNewRejectsALaneWithoutAChatPath(t *testing.T) {
	if _, err := lanewire.New(lanes.Lane{ID: "x"}, lanewire.Options{}); err == nil {
		t.Fatal("New accepted a lane with no chat path")
	}
}

// The lane's own table is the contract: forwarding an id it never advertised
// only buys a 404.
func TestChatCompletionsRefusesAnUndeclaredModelBeforeSending(t *testing.T) {
	m := testmock.New()
	defer m.Close()
	c := chatClient(t, mockLane(t, m))

	req := chatReq(true)
	req.Model = "vendor/other:free"
	req.Body = []byte(`{"model":"vendor/other:free"}`)
	_, err := c.ChatCompletions(context.Background(), req)
	if !errors.Is(err, lanewire.ErrModelUnavailable) {
		t.Fatalf("undeclared model error = %v, want ErrModelUnavailable", err)
	}
	if len(m.Requests()) != 0 {
		t.Fatal("an undeclared model reached the lane; the guard must fire before the request")
	}
}

func TestChatCompletionsClassifiesARefusal(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"quota wall", 429, `{"error":{"message":"rate limit exceeded"}}`, lanewire.ErrRateLimited},
		{"model verdict", 404, `{"error":{"code":"model_not_found"}}`, lanewire.ErrModelUnavailable},
		{"credential demand", 401, `{"error":{"message":"no key"}}`, lanewire.ErrCredentialRequired},
		{"upstream failure", 503, `Service Unavailable`, lanewire.ErrUpstream},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := testmock.New()
			defer m.Close()
			m.ScriptRefusal("/chat/completions", tc.status, map[string]string{"Content-Type": "application/json"}, tc.body)

			c := chatClient(t, mockLane(t, m))
			req := chatReq(false)
			req.Stream = true
			_, err := c.ChatCompletions(context.Background(), req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			var refusal *lanewire.Error
			if !errors.As(err, &refusal) {
				t.Fatalf("error %v is not a classified *lanewire.Error", err)
			}
			if refusal.Lane != "mocklane" || refusal.Model != laneModelID {
				t.Errorf("refusal names %q/%q, want mocklane/%s", refusal.Lane, refusal.Model, laneModelID)
			}
		})
	}
}

// A healthy stream must reach the caller byte for byte: the guard reads ahead
// for the first frame, so a chunk boundary it happened to split must survive.
func TestStreamPassthroughLosesNoBytes(t *testing.T) {
	frames := okStream +
		"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\" and\"},\"finish_reason\":null}]}\n\n" +
		"data: [DONE]\n\n"
	m := testmock.New()
	defer m.Close()
	m.ScriptChatStream("/chat/completions", frames)

	c := chatClient(t, mockLane(t, m))
	rc, err := c.ChatCompletions(context.Background(), chatReq(true))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != frames {
		t.Fatalf("stream body was altered:\ngot:  %q\nwant: %q", got, frames)
	}
}

// A quota wall delivered INSIDE a 200 stream must not be relayed as a
// completed turn: the first read reports the refusal instead.
func TestStreamErrorFrameFailsTheFirstRead(t *testing.T) {
	m := testmock.New()
	defer m.Close()
	m.ScriptChatStream("/chat/completions", "data: {\"error\":{\"code\":\"paid_model_auth_required\"}}\n\ndata: [DONE]\n\n")

	c := chatClient(t, mockLane(t, m))
	rc, err := c.ChatCompletions(context.Background(), chatReq(true))
	if err != nil {
		t.Fatalf("an in-stream refusal was reported at call time: %v", err)
	}
	defer func() { _ = rc.Close() }()
	_, err = io.ReadAll(rc)
	if !errors.Is(err, lanewire.ErrUpstream) {
		t.Fatalf("read error = %v, want ErrUpstream (the turn produced no content)", err)
	}
	var refusal *lanewire.Error
	if !errors.As(err, &refusal) || !refusal.InStream {
		t.Fatalf("error %v is not an in-stream lanewire.Error", err)
	}
}

// The same guard applies to a non-streaming 200 body: an error envelope there
// is a failed turn, not a document to hand the client.
func TestNonStreamErrorEnvelopeIsRefused(t *testing.T) {
	m := testmock.New()
	defer m.Close()
	m.ScriptChatJSON("/chat/completions", `{"error":{"code":"insufficient_quota"}}`)

	c := chatClient(t, mockLane(t, m))
	_, err := c.ChatCompletions(context.Background(), chatReq(false))
	if !errors.Is(err, lanewire.ErrUpstream) {
		t.Fatalf("error = %v, want ErrUpstream", err)
	}
}

func TestNonStreamBodyIsReturnedUnchanged(t *testing.T) {
	doc := `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}]}`
	m := testmock.New()
	defer m.Close()
	m.ScriptChatJSON("/chat/completions", doc)

	c := chatClient(t, mockLane(t, m))
	rc, err := c.ChatCompletions(context.Background(), chatReq(false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != doc {
		t.Fatalf("body = %q, want it unchanged", got)
	}
}

// A transport failure carries no status, so it can carry no model verdict.
func TestTransportFailureHasNoVerdict(t *testing.T) {
	m := testmock.New()
	lane := mockLane(t, m)
	m.Close() // the listener is gone: every request now fails to connect

	c := chatClient(t, lane)
	_, err := c.ChatCompletions(context.Background(), chatReq(false))
	if !errors.Is(err, lanewire.ErrUpstream) {
		t.Fatalf("transport failure error = %v, want ErrUpstream", err)
	}
}

func TestEmptyBodyIsRejected(t *testing.T) {
	m := testmock.New()
	defer m.Close()
	c := chatClient(t, mockLane(t, m))
	if _, err := c.ChatCompletions(context.Background(), lanewire.Request{Model: laneModelID}); err == nil {
		t.Fatal("an empty lane body was sent")
	}
}

// An https lane must never be walked down to plaintext: the link carries the
// client's prompts even though it carries no credential.
func TestRedirectDowngradeIsRefused(t *testing.T) {
	plain := testmock.New()
	defer plain.Close()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL()+"/chat/completions", http.StatusFound)
	}))
	defer tlsSrv.Close()

	c, err := lanewire.New(lanes.Lane{
		ID:       "mocklane",
		BaseURL:  tlsSrv.URL,
		ChatPath: "/chat/completions",
		Auth:     lanes.AuthNone,
		Models:   []lanes.ModelDef{{ID: laneModelID, Shapes: []lanes.Shape{lanes.ShapeChat}}},
	}, lanewire.Options{HTTPClient: tlsSrv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ChatCompletions(context.Background(), chatReq(false))
	if !errors.Is(err, lanewire.ErrUpstream) {
		t.Fatalf("downgrade redirect error = %v, want ErrUpstream", err)
	}
	if !strings.Contains(err.Error(), "refusing https") {
		t.Fatalf("error %v does not name the refused downgrade", err)
	}
	if len(plain.Requests()) != 0 {
		t.Fatal("the downgraded request reached the plaintext server")
	}
}
