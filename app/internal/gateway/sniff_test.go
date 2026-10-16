package gateway_test

// Ported from dsh-our-free-model scripts/sniff-test.mjs (MIT © 2026 Ebony-Vinyl)
// — https://github.com/Ebony-Vinyl/dsh-our-free-model. The script drove the real
// poster against a local stand-in that mislabelled its own body; here the same
// cases drive the sniff/head/replay primitives directly, over scripted readers
// and net.Pipe, so no socket and no upstream are involved.
//
// The point of every case is the same: the body decides, and the bytes spent
// deciding are replayed, never discarded.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"freelane/app/internal/gateway"
)

// scriptedBody hands out one canned chunk per Read, the way a socket delivers a
// frame stream piece by piece. With hold set it keeps the connection open after
// the last chunk — silence, not EOF — until Close.
type scriptedBody struct {
	pieces [][]byte
	hold   bool

	started chan struct{}
	once    sync.Once

	mu     sync.Mutex
	reads  int
	closed bool
	gate   chan struct{}
}

func newScriptedBody(hold bool, pieces ...string) *scriptedBody {
	body := &scriptedBody{hold: hold, started: make(chan struct{}), gate: make(chan struct{})}
	for _, piece := range pieces {
		body.pieces = append(body.pieces, []byte(piece))
	}
	return body
}

func (b *scriptedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	b.mu.Lock()
	if b.reads < len(b.pieces) {
		chunk := b.pieces[b.reads]
		b.reads++
		b.mu.Unlock()
		return copy(p, chunk), nil
	}
	hold := b.hold
	b.mu.Unlock()
	if !hold {
		return 0, io.EOF
	}
	<-b.gate
	return 0, io.ErrClosedPipe
}

func (b *scriptedBody) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		close(b.gate)
	}
	return nil
}

func (b *scriptedBody) readCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reads
}

func (b *scriptedBody) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

// errBody delivers one chunk and then fails outright: the bytes that came with
// a failure must still reach the consumer.
type errBody struct {
	chunk []byte
	sent  bool
}

func (b *errBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, b.chunk), nil
	}
	return 0, io.ErrUnexpectedEOF
}

func (b *errBody) Close() error { return nil }

// sseAnswer renders the OpenAI chat frame stream the script's stand-in served.
func sseAnswer(text string) string {
	frame := func(payload string) string {
		return "data: {\"id\":\"resp-1\",\"object\":\"chat.completion.chunk\",\"model\":\"" + modelA +
			"\",\"choices\":[{\"index\":0," + payload + "}]}\n\n"
	}
	return frame(`"delta":{"content":"`+text+`"}`) +
		frame(`"delta":{},"finish_reason":"stop"`) +
		"data: [DONE]\n\n"
}

// routeSniffed is the caller contract in miniature: sniff the head, then hand
// every byte of it on — replay it as a stream for an SSE body, read the
// remainder for anything else — and never let a declared Content-Type decide.
func routeSniffed(ctx context.Context, contentType string, body io.ReadCloser) (gateway.Shape, string, []byte, error) {
	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, 2*time.Second)
	if err != nil {
		return 0, contentType, nil, err
	}
	switch head.Shape() {
	case gateway.ShapeSSE:
		raw, err := io.ReadAll(head.Replay())
		return gateway.ShapeSSE, contentType, raw, err
	case gateway.ShapeEmpty:
		_ = head.Close()
		return gateway.ShapeEmpty, contentType, nil, nil
	default:
		text, err := head.ReadRemainder(ctx)
		return head.Shape(), contentType, []byte(text), err
	}
}

// ── the classifier on its own ────────────────────────────────────────────────

func TestSniffBody(t *testing.T) {
	cases := []struct {
		name string
		text string
		want gateway.Shape
	}{
		{"leading blank lines do not hide a stream", "\n\n  data: {\"a\":1}", gateway.ShapeSSE},
		{"a byte-order mark does not hide a stream", "\uFEFFdata: {\"a\":1}", gateway.ShapeSSE},
		{"an event line is a stream too", "event: response.created\ndata: {}", gateway.ShapeSSE},
		{"so is a keep-alive comment", ": ping\n\ndata: {}", gateway.ShapeSSE},
		{"an id line is a stream too", "id: 7\ndata: {}", gateway.ShapeSSE},
		{"and a retry line", "retry: 1000\n", gateway.ShapeSSE},
		{"spaces before a field colon are still a field", "data : {\"a\":1}", gateway.ShapeSSE},
		{"an envelope is JSON", "{\"error\":{\"type\":\"RegionError\"}}", gateway.ShapeJSON},
		{"so is a list", "[{\"id\":\"a\"}]", gateway.ShapeJSON},
		{"and an envelope behind whitespace", "\n\t[1,2]", gateway.ShapeJSON},
		{"nothing is nothing", "   \n ", gateway.ShapeEmpty},
		{"an empty string is empty", "", gateway.ShapeEmpty},
		{"and prose is unrecognised", "<html>nope", gateway.ShapeUnknown},
		{"a field name without its colon is not a stream", "data {\"a\":1}", gateway.ShapeUnknown},
		{"a field name that is merely a prefix is not a stream", "idle: 5", gateway.ShapeUnknown},
		{"a field line inside the 64-character window is found", strings.Repeat("x", 58) + "\ndata: {}", gateway.ShapeSSE},
		{"a field line past the window stays unknown", strings.Repeat("x", 100) + "\ndata: {}", gateway.ShapeUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := gateway.SniffBody(tc.text); got != tc.want {
				t.Fatalf("SniffBody(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

// ── the header is a hint; the body is the verdict ────────────────────────────

func TestSniffIgnoresContentType(t *testing.T) {
	ctx := context.Background()
	answer := sseAnswer("streamed anyway")
	// The reported case: a 200 labelled JSON over an obvious SSE frame stream.
	// An honest text/event-stream label must not change the answer either.
	declared := []string{"application/json", "text/event-stream; charset=utf-8", "application/octet-stream"}

	for _, contentType := range declared {
		shape, _, raw, err := routeSniffed(ctx, contentType, newScriptedBody(false, answer))
		if err != nil {
			t.Fatalf("%s: %v", contentType, err)
		}
		if shape != gateway.ShapeSSE {
			t.Errorf("%s: shape = %v, want sse", contentType, shape)
		}
		if string(raw) != answer {
			t.Errorf("%s: body = %q, want the body that was served", contentType, raw)
		}
	}
}

// ── chunk boundaries: the sniff may not consume a partial frame ──────────────

func TestReadHeadSplitFrame(t *testing.T) {
	ctx := context.Background()
	answer := sseAnswer("你好，世界")
	// Cut the byte stream mid-frame and mid-character: the head stops at the
	// first frame it can classify and the replay hands the whole stream back
	// byte for byte.
	cut := strings.Index(answer, "好")
	body := newScriptedBody(false, answer[:cut+1], answer[cut+1:])

	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Shape() != gateway.ShapeSSE {
		t.Fatalf("shape = %v, want sse (the first frame said so)", head.Shape())
	}
	if head.Done() {
		t.Fatal("the body is not finished: the cut only landed inside the first read")
	}
	if strings.ContainsRune(head.Text(), utf8.RuneError) {
		t.Fatalf("the head text replaced a character split across reads: %q", head.Text())
	}
	raw, err := io.ReadAll(head.Replay())
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if string(raw) != answer {
		t.Fatalf("replayed %q, want the body that was served (%q)", raw, answer)
	}
}

func TestSniffWindowAndDecoderShareTheBoundary(t *testing.T) {
	ctx := context.Background()
	// The window ends after 4 096 bytes and the last one is the lead byte of a
	// three-byte character: the lead byte is held back by the decoder, and the
	// remainder continues on the same decoder, so the character survives.
	pad := strings.Repeat("x", gateway.SniffBytes-1)
	body := newScriptedBody(false, pad+"\xe4", "\xbd\xa0!")

	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Len() != gateway.SniffBytes {
		t.Fatalf("head spent %d bytes, want exactly the window (%d)", head.Len(), gateway.SniffBytes)
	}
	if head.Shape() != gateway.ShapeUnknown {
		t.Fatalf("shape = %v, want unknown for a body with no shape at all", head.Shape())
	}
	if len(head.Text()) != gateway.SniffBytes-1 {
		t.Fatalf("head text is %d bytes: the held lead byte should not be text yet", len(head.Text()))
	}
	text, err := head.ReadRemainder(ctx)
	if err != nil {
		t.Fatalf("ReadRemainder: %v", err)
	}
	if want := pad + "你!"; text != want {
		t.Fatalf("remainder text = %q, want %q", text, want)
	}
	if strings.ContainsRune(text, utf8.RuneError) {
		t.Fatalf("a character split across the window was replaced: %q", text)
	}
}

// ── the window caps the head, not the body ──────────────────────────────────

func TestReplayKeepsEveryBytePastTheWindow(t *testing.T) {
	ctx := context.Background()
	body := newScriptedBody(false,
		strings.Repeat("x", gateway.SniffBytes),
		strings.Repeat("y", 2000),
		strings.Repeat("z", 10))
	want := strings.Repeat("x", gateway.SniffBytes) + strings.Repeat("y", 2000) + strings.Repeat("z", 10)

	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Len() != gateway.SniffBytes {
		t.Fatalf("head spent %d bytes, want the window (%d)", head.Len(), gateway.SniffBytes)
	}
	if body.readCount() != 1 {
		t.Fatalf("the head read the body %d times, want 1: the window ends the head", body.readCount())
	}
	raw, err := io.ReadAll(head.Replay())
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(raw) != len(want) {
		t.Fatalf("replayed %d bytes, want %d — bytes lost or duplicated", len(raw), len(want))
	}
	if string(raw) != want {
		t.Fatal("the replayed stream is not the body that was served, byte for byte")
	}
}

// ── a stream that has said what it is does not wait for the window ───────────

func TestReadHeadStopsWhenTheBodySaysItIsAStream(t *testing.T) {
	ctx := context.Background()
	answer := sseAnswer("short and finished")
	// The server has finished typing and keeps the connection open: filling the
	// rest of the window would sit here until the deadline and take the answer
	// down with the cancelled connection.
	body := newScriptedBody(true, answer)

	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, 5*time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Shape() != gateway.ShapeSSE {
		t.Fatalf("shape = %v, want sse", head.Shape())
	}
	if head.Done() {
		t.Fatal("a held connection is not a finished body")
	}
	if body.readCount() != 1 {
		t.Fatalf("the head read the body %d times: a classified stream must end the sniff", body.readCount())
	}
	stream := head.Replay()
	raw, err := io.ReadAll(io.LimitReader(stream, int64(len(answer))))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if string(raw) != answer {
		t.Fatalf("replayed %q, want %q", raw, answer)
	}
	if err := stream.Cancel(); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := stream.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("read after cancel = %v, want EOF", err)
	}
	if err := stream.Cancel(); err != nil {
		t.Fatalf("cancel is not idempotent: %v", err)
	}
}

func TestReplayOnAHeldConnectionCancelsThrough(t *testing.T) {
	answer := sseAnswer("short and finished")
	peer, ours := net.Pipe()
	writerErr := make(chan error, 1)
	go func() {
		if _, err := peer.Write([]byte(answer)); err != nil {
			writerErr <- err
			return
		}
		// An answer and then silence: the connection stays open until it is
		// cancelled.
		_, err := peer.Write([]byte(": keep-alive\n\n"))
		writerErr <- err
	}()

	head, err := gateway.ReadHead(context.Background(), ours, gateway.SniffBytes, 5*time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Shape() != gateway.ShapeSSE || head.Done() {
		t.Fatalf("shape = %v, done = %v, want sse on a held connection", head.Shape(), head.Done())
	}
	stream := head.Replay()
	raw, err := io.ReadAll(io.LimitReader(stream, int64(len(answer))))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if string(raw) != answer {
		t.Fatalf("replayed %q, want %q", raw, answer)
	}
	if err := stream.Cancel(); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	select {
	case err := <-writerErr:
		if err == nil {
			t.Fatal("the held write should have failed once the stream was cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the stream did not release the held connection")
	}
}

// ── not a stream: the old paths, unchanged ──────────────────────────────────

func TestReadHeadEmptyBody(t *testing.T) {
	ctx := context.Background()
	head, err := gateway.ReadHead(ctx, newScriptedBody(false), gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Shape() != gateway.ShapeEmpty {
		t.Fatalf("shape = %v, want empty", head.Shape())
	}
	if !head.Done() || head.Len() != 0 {
		t.Fatalf("done = %v, spent = %d, want a finished body with nothing in it", head.Done(), head.Len())
	}
	text, err := head.ReadRemainder(ctx)
	if err != nil {
		t.Fatalf("ReadRemainder: %v", err)
	}
	if text != "" {
		t.Fatalf("remainder = %q, want empty", text)
	}
}

func TestReadHeadJSONBody(t *testing.T) {
	ctx := context.Background()
	envelope := `{"id":"resp-1","status":"completed"}`

	head, err := gateway.ReadHead(ctx, newScriptedBody(false, envelope), gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Shape() != gateway.ShapeJSON {
		t.Fatalf("shape = %v, want json", head.Shape())
	}
	if !head.Done() {
		t.Fatal("the body ended inside the head, so it is Done")
	}
	text, err := head.ReadRemainder(ctx)
	if err != nil {
		t.Fatalf("ReadRemainder: %v", err)
	}
	if text != envelope {
		t.Fatalf("remainder = %q, want %q", text, envelope)
	}
	if !json.Valid([]byte(text)) {
		t.Fatal("the JSON envelope no longer parses")
	}

	// A JSON envelope big enough to cross the sniff window, with a multi-byte
	// character sitting on the boundary: built by padding to 4 095 bytes and
	// then writing the character, so the split lands at the window by
	// construction.
	pad := `{"note":"` + strings.Repeat("x", 4086)
	if len(pad) != gateway.SniffBytes-1 {
		t.Fatalf("the pad is %d bytes, want %d", len(pad), gateway.SniffBytes-1)
	}
	straddle, err := gateway.ReadHead(ctx, newScriptedBody(false, pad, "你好\"}\n"), gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if straddle.Shape() != gateway.ShapeJSON || straddle.Done() {
		t.Fatalf("shape = %v, done = %v, want json still open", straddle.Shape(), straddle.Done())
	}
	text, err = straddle.ReadRemainder(ctx)
	if err != nil {
		t.Fatalf("ReadRemainder: %v", err)
	}
	var doc struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatalf("the straddled envelope does not parse: %v: %q", err, text)
	}
	if want := strings.Repeat("x", 4086) + "你好"; doc.Note != want {
		t.Fatalf("note = %q, want %q", doc.Note, want)
	}
}

func TestReadHeadHTMLPageIsUnknown(t *testing.T) {
	ctx := context.Background()
	page := "<html><body>bad gateway</body></html>"

	head, err := gateway.ReadHead(ctx, newScriptedBody(false, page), gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Shape() != gateway.ShapeUnknown {
		t.Fatalf("shape = %v, want unknown for markup", head.Shape())
	}
	text, err := head.ReadRemainder(ctx)
	if err != nil {
		t.Fatalf("ReadRemainder: %v", err)
	}
	if text != page {
		t.Fatalf("remainder = %q, want the page the caller will quote", text)
	}
}

// ── the head carries its own deadline, and its own cancellation ─────────────

func TestReadHeadTimesOutOnAConnectionThatSaysNothing(t *testing.T) {
	body := newScriptedBody(true) // the request is accepted and no byte follows
	head, err := gateway.ReadHead(context.Background(), body, gateway.SniffBytes, 50*time.Millisecond)
	if !errors.Is(err, gateway.ErrSniffTimeout) {
		t.Fatalf("ReadHead = %v, want ErrSniffTimeout", err)
	}
	if head != nil {
		t.Fatal("a head that timed out has nothing for the caller to replay")
	}
	if !body.isClosed() {
		t.Fatal("the body was not closed on the way out, so its read outlives the request")
	}
}

func TestReadHeadAbortsWithTheCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	body := newScriptedBody(true)
	go func() {
		<-body.started // the abort lands mid-read, not before it
		cancel()
	}()

	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, time.Minute)
	if !errors.Is(err, gateway.ErrSniffAborted) {
		t.Fatalf("ReadHead = %v, want ErrSniffAborted", err)
	}
	if head != nil {
		t.Fatal("an aborted head has nothing for the caller to replay")
	}
	if !body.isClosed() {
		t.Fatal("the body was not closed on the way out")
	}
}

func TestReadRemainderAbortsWithTheCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	// A head that ends on the window with the body still open: the remainder is
	// the only reader left, and the caller's cancellation has to reach it.
	body := newScriptedBody(true, strings.Repeat("x", gateway.SniffBytes))
	head, err := gateway.ReadHead(ctx, body, gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Done() {
		t.Fatal("the body is still open, so the head is not Done")
	}
	cancel()
	if _, err := head.ReadRemainder(ctx); !errors.Is(err, gateway.ErrSniffAborted) {
		t.Fatalf("ReadRemainder = %v, want ErrSniffAborted", err)
	}
	if !body.isClosed() {
		t.Fatal("the body was not closed when the remainder was abandoned")
	}
}

func TestCloseReleasesABodyWithoutReplayingIt(t *testing.T) {
	body := newScriptedBody(true, strings.Repeat("x", gateway.SniffBytes))
	head, err := gateway.ReadHead(context.Background(), body, gateway.SniffBytes, time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if err := head.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !body.isClosed() {
		t.Fatal("Close did not release the body")
	}
	if err := head.Close(); err != nil {
		t.Fatalf("Close is not idempotent: %v", err)
	}
}

func TestReplayReportsBytesBeforeATerminalReadError(t *testing.T) {
	// A failure at the end of a body must not cost the bytes that came with it:
	// the replayed stream yields them first, then the error.
	body := &errBody{chunk: []byte(`{"a":1}`)}
	head, err := gateway.ReadHead(context.Background(), body, len(body.chunk), time.Second)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	raw, err := io.ReadAll(head.Replay())
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("replay = %v, want the read failure", err)
	}
	if string(raw) != string(body.chunk) {
		t.Fatalf("replayed %q, want the bytes that arrived before the failure", raw)
	}
}
