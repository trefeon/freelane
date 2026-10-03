// omp_session_concurrency_test.go — OMP concurrency audit (slice C) HTTP proof.
//
// Two overlapping same-model OMP clients through the full server → pool →
// upstream stack against a hermetic enforcing upstream: overlapping wire
// chats on one account are refused with 409 session_superseded (the
// user-reported ground truth), sequential chats on the shared instance always
// succeed. Pre-fix this test is red (one client takes the 409); with the
// per-account turn gate it is green: both clients finish with separate
// content, separate tool-call IDs, and separate usage blocks on the one
// reused session, each run FINISHed exactly once.
//
// Run (coordinator):
//
//	go test ./backend/internal/server/ -run 'TestOmpAuditOverlappingSameModel' -count=1 -race
//
// Red run (without the fix):
//
//	git stash push backend/internal/pool/turn_gate.go backend/internal/pool/pool.go backend/internal/pool/maturity.go
//	go test ./backend/internal/server/ -run 'TestOmpAuditOverlappingSameModel' -count=1
package server_test

import (
	"bytes"
	"freebuff-proxy/backend/internal/testutil"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ompAuditHTTPEnforcer is the server-slice counterpart of the pool-slice
// enforcer: same overlap→409 contract, but responses echo the request's own
// marker, tool name, and usage totals so the test can prove per-client
// separation end to end.
type ompAuditHTTPEnforcer struct {
	mu         sync.Mutex
	inFlight   int
	chats      int
	collisions int
	starts     []time.Time
	ends       []time.Time
	latch      time.Duration
	delay      time.Duration
	seq        atomic.Int64
	// mock sources per-request bodies: the mock drains the wire body
	// before delegating to this handler, so r.Body is already consumed.
	mock *testutil.MockUpstream
}

func (e *ompAuditHTTPEnforcer) snapshot() (chats, collisions int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.chats, e.collisions
}

func (e *ompAuditHTTPEnforcer) windows() (starts, ends []time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]time.Time(nil), e.starts...), append([]time.Time(nil), e.ends...)
}

func (e *ompAuditHTTPEnforcer) handler(w http.ResponseWriter, r *http.Request) {
	// The current request's body is the mock's last recorded chat body: the
	// gate serializes wire chats, so no other POST can interleave between
	// the mock's record and this handler.
	body := ""
	if recorded := e.mock.RecordedChatBodiesSnapshot(); len(recorded) > 0 {
		body = recorded[len(recorded)-1]
	}
	e.mu.Lock()
	if e.inFlight > 0 {
		e.collisions++
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":"session_superseded","message":"Another instance of freebuff has taken over this session. Only one instance per account is allowed."}`)
		return
	}
	e.inFlight++
	e.chats++
	arrival := e.chats
	start := time.Now()
	e.starts = append(e.starts, start)
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.inFlight--
		e.ends = append(e.ends, time.Now())
		e.mu.Unlock()
	}()

	// Rendezvous latch so the pre-fix collision is deterministic: the first
	// arrival holds the window open for its companion. Serialized (fixed)
	// turns out-wait it and record zero collisions.
	if e.latch > 0 {
		deadline := time.Now().Add(e.latch)
		for time.Now().Before(deadline) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			e.mu.Lock()
			seen := e.chats
			e.mu.Unlock()
			if seen > arrival {
				break
			}
		}
	}
	if e.delay > 0 {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(e.delay):
		}
	}

	marker := "unknown"
	if strings.Contains(body, "alpha-task") {
		marker = "alpha"
	} else if strings.Contains(body, "beta-task") {
		marker = "beta"
	}
	tool := "unknown_tool"
	if i := strings.Index(body, `"name":"`); i >= 0 {
		rest := body[i+len(`"name":"`):]
		if j := strings.Index(rest, `"`); j > 0 {
			tool = rest[:j]
		}
	}
	prompt, completion, total := 7, 5, 12
	if marker == "beta" {
		prompt, completion, total = 20, 14, 34
	}
	n := e.seq.Add(1)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, testutil.SSEEvent(`{"id":"chatcmpl-omp-`+marker+`","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"`+marker+`-resp"},"finish_reason":null}]}`))
	_, _ = io.WriteString(w, testutil.SSEEvent(`{"id":"chatcmpl-omp-`+marker+`","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"id":"call-`+marker+`","type":"function","function":{"name":"`+tool+`","arguments":"{}"}}]},"finish_reason":null}]}`))
	_, _ = io.WriteString(w, testutil.SSEEvent(`{"id":"chatcmpl-omp-`+marker+`","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":`+strconv.Itoa(prompt)+`,"completion_tokens":`+strconv.Itoa(completion)+`,"total_tokens":`+strconv.Itoa(total)+`}}`))
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	_ = n
}

func ompAuditToolBody(marker, tool string) []byte {
	return []byte(`{"model":"` + modelA + `","messages":[{"role":"user","content":"` + marker + `-task"}],"tools":[{"type":"function","function":{"name":"` + tool + `","description":"audit tool","parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}}}],"stream":true}`)
}

func TestOmpAuditOverlappingSameModelBothFinish(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	enforcer := &ompAuditHTTPEnforcer{latch: time.Second, delay: 200 * time.Millisecond, mock: mock}
	mock.ChatHandler = enforcer.handler
	ts, _ := newTestServerCfg(t, []string{"sk-omp"}, nil, mock)
	chatURL := ts.URL + "/v1/chat/completions"
	hdr := map[string]string{"Authorization": "Bearer sk-omp"}

	barrier := make(chan struct{})
	type outcome struct {
		status int
		body   string
		err    error
	}
	results := make(chan outcome, 2)
	// Manual POSTs (not doJSON): doJSON calls t.Fatal internally, which
	// must run on the test goroutine — here failures ride the channel.
	post := func(payload []byte) outcome {
		req, err := http.NewRequest(http.MethodPost, chatURL, bytes.NewReader(payload))
		if err != nil {
			return outcome{err: err}
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := testClient.Do(req)
		if err != nil {
			return outcome{err: err}
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: resp.StatusCode, body: string(data)}
	}
	go func() {
		<-barrier
		results <- post(ompAuditToolBody("alpha", "alpha_tool"))
	}()
	go func() {
		<-barrier
		results <- post(ompAuditToolBody("beta", "beta_tool"))
	}()
	close(barrier)

	got := []outcome{<-results, <-results}
	for i, o := range got {
		if o.err != nil {
			t.Fatalf("client %d request failed: %v", i, o.err)
		}
		if o.status != http.StatusOK {
			t.Fatalf("client %d status = %d, want 200 (both overlapping turns finish): %s", i, o.status, o.body)
		}
	}
	var alpha, beta string
	for _, o := range got {
		switch {
		case strings.Contains(o.body, "alpha-resp"):
			alpha = o.body
		case strings.Contains(o.body, "beta-resp"):
			beta = o.body
		}
	}
	if alpha == "" || beta == "" {
		t.Fatalf("responses not separated into alpha/beta contents: %v", got)
	}
	// Separate content, tool IDs, tool names, and usage — and no cross
	// contamination between the two turns.
	for _, want := range []string{"alpha-resp", `"call-alpha"`, "alpha_tool", `"total_tokens":12`} {
		if !strings.Contains(alpha, want) {
			t.Errorf("alpha response missing %s:\n%s", want, alpha)
		}
	}
	for _, banned := range []string{"beta-resp", "call-beta", "beta_tool", `"total_tokens":34`} {
		if strings.Contains(alpha, banned) {
			t.Errorf("alpha response contaminated with %s:\n%s", banned, alpha)
		}
	}
	for _, want := range []string{"beta-resp", `"call-beta"`, "beta_tool", `"total_tokens":34`} {
		if !strings.Contains(beta, want) {
			t.Errorf("beta response missing %s:\n%s", want, beta)
		}
	}
	for _, banned := range []string{"alpha-resp", "call-alpha", "alpha_tool", `"total_tokens":12`} {
		if strings.Contains(beta, banned) {
			t.Errorf("beta response contaminated with %s:\n%s", banned, beta)
		}
	}

	if chats, collisions := enforcer.snapshot(); chats != 2 || collisions != 0 {
		t.Errorf("upstream chats/collisions = %d/%d, want 2/0 (serialized, none refused)", chats, collisions)
	}
	starts, ends := enforcer.windows()
	if len(starts) != 2 || len(ends) != 2 {
		t.Fatalf("upstream windows = %d/%d, want 2/2", len(starts), len(ends))
	}
	// Serialization proof: the later chat started only after the earlier
	// one ended (no wire overlap on the shared session).
	firstEnd := ends[0]
	if ends[1].Before(firstEnd) {
		firstEnd = ends[1]
	}
	lastStart := starts[0]
	if starts[1].After(lastStart) {
		lastStart = starts[1]
	}
	if lastStart.Before(firstEnd) {
		t.Errorf("wire overlap: last start %v before first end %v (turns must serialize)", lastStart, firstEnd)
	}

	if got := mock.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("session creates = %d, want 1 (same session reused, no paid session per turn)", got)
	}
	if got := len(mock.StartedRunsSnapshot()); got != 2 {
		t.Errorf("started runs = %d, want 2 (one START per turn)", got)
	}
	finished := mock.FinishedRunsSnapshot()
	if len(finished) != 2 {
		t.Fatalf("finished runs = %d, want 2 (FINISH exactly once per run)", len(finished))
	}
	if finished[0].RunID == finished[1].RunID {
		t.Errorf("both FINISHes name %s (want distinct per-turn runs)", finished[0].RunID)
	}
	for _, f := range finished {
		if f.TotalSteps != 1 {
			t.Errorf("run %s steps = %d, want 1", f.RunID, f.TotalSteps)
		}
		if f.Status != "completed" {
			t.Errorf("run %s status = %q, want completed", f.RunID, f.Status)
		}
	}
}
