// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Body-shape sniffing, head reading and replay: what an upstream answer is,
// decided by the body itself rather than by its `Content-Type`.
//
// The lane is known to answer 200 with a JSON content type over an ordinary SSE
// frame stream. Trusting the header cost the whole turn two ways at once: a
// whole-body read buffered a live stream to the end before a single token could
// be yielded, and the buffer then did not parse as JSON — whose failure the
// availability probe read as a refused model. So the front of the body is read,
// classified, and then replayed into the consumer: the bytes spent looking at it
// are never swallowed.
//
// CALLER CONTRACT: sniff, then ALWAYS replay. ReadHead takes the bytes it needed
// to decide the shape, and those bytes are still owed to the consumer. Hand the
// Head to Replay (a cancelable byte stream, the SSE path) or read it out with
// ReadRemainder (the whole-body path). The only Head that may be dropped without
// replaying is one that makes the caller throw the answer away entirely, and
// even then Close it rather than leaving the upstream connection open.

package gateway

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// SniffBytes is how many bytes of a response body are read before deciding what
// the body is. The bytes spent looking are replayed into the reader, never
// swallowed by a whole-body read, which would buffer a live stream to the end
// before yielding a single token.
const SniffBytes = 4096

// sniffFieldWindow is how far into the body an SSE field name is looked for:
// the source's `^(?:data|event|id|retry)[ \t]*:` within its first 64
// characters.
const sniffFieldWindow = 64

// Shape is what the front of a response body looks like.
type Shape uint8

const (
	// ShapeEmpty is a body of nothing but whitespace — including a body that
	// never sent a byte.
	ShapeEmpty Shape = iota
	// ShapeSSE is an SSE frame stream: a keep-alive comment or an SSE field
	// name at the front of a line.
	ShapeSSE
	// ShapeJSON is a JSON envelope, an object or an array.
	ShapeJSON
	// ShapeUnknown is anything else — in practice a front proxy's HTML error
	// page, or an answer the window was too short to recognise.
	ShapeUnknown
)

// String names the shape the way the source plugin does.
func (s Shape) String() string {
	switch s {
	case ShapeEmpty:
		return "empty"
	case ShapeSSE:
		return "sse"
	case ShapeJSON:
		return "json"
	case ShapeUnknown:
		return "unknown"
	}
	return "unknown"
}

// SniffBody classifies the beginning of a response body by shape.
//
// The text may be a partial stream: only the first 64 characters are searched
// for an SSE field, so a stream whose field line sits past that window stays
// unknown until more of it arrives. A byte-order mark and leading whitespace
// are skipped, so neither hides the shape.
func SniffBody(text string) Shape {
	head := trimStartJS(strings.TrimPrefix(text, "\uFEFF"))
	if head == "" {
		return ShapeEmpty
	}
	if head[0] == ':' || sseFieldWithin(head, sniffFieldWindow) {
		return ShapeSSE
	}
	if head[0] == '{' || head[0] == '[' {
		return ShapeJSON
	}
	return ShapeUnknown
}

// sseFieldWithin reports whether a line inside the first window characters of
// head begins with an SSE field name and its colon — the source's
// `^(?:data|event|id|retry)[ \t]*:` with the multiline flag.
//
// The window counts characters, not bytes, so a body that is not ASCII gets the
// same 64 characters to declare itself. A line the window cuts in half cannot
// match: the field name and its colon both have to fall inside it.
func sseFieldWithin(head string, window int) bool {
	prefix := head[:len(cutRunes(head, window))]
	for _, line := range strings.Split(prefix, "\n") {
		if isSSEField(line) {
			return true
		}
	}
	return false
}

// isSSEField reports whether line is an SSE field name followed by optional
// spaces or tabs and a colon. The source's alternation is order-sensitive and
// anchored: "datax:" is not a field, and neither is "idle:".
func isSSEField(line string) bool {
	for _, name := range [...]string{"data", "event", "id", "retry"} {
		if !strings.HasPrefix(line, name) {
			continue
		}
		rest := line[len(name):]
		i := 0
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
			i++
		}
		if i < len(rest) && rest[i] == ':' {
			return true
		}
	}
	return false
}

// cutRunes returns s cut to its first n runes; n <= 0 cuts everything. The
// source's `slice(0, 64)` counts UTF-16 code units, characters are the closest
// Go equivalent, and both are only ever used to bound the field-name search.
func cutRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// trimStartJS strips the whitespace JavaScript's `String.prototype.trimStart`
// strips: tab, LF, VT, FF, CR, space, NBSP, ZWNBSP and Unicode's Zs group.
// unicode.IsSpace would additionally strip NEL (U+0085), which is not
// whitespace to JavaScript.
func trimStartJS(s string) string {
	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isJSSpace(r) {
			break
		}
		i += size
	}
	return s[i:]
}

// isJSSpace reports whether r is one of the code points `trimStart` removes.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00A0, 0x1680,
		0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// byteDecoder is a streaming UTF-8 decoder — the Go side of the one TextDecoder
// the source shares between the head and the remainder. A character whose bytes
// are split across two chunks, or across the sniff window, must still decode to
// one rune, so the tail of an incomplete sequence is held back instead of being
// replaced.
type byteDecoder struct {
	pending []byte
}

// decode returns the text of b, holding back a trailing incomplete sequence for
// the next chunk. With stream false (the end of the body) nothing is held back:
// an incomplete sequence is reported as U+FFFD, the way a flushed TextDecoder
// reports it.
func (d *byteDecoder) decode(b []byte, stream bool) string {
	if len(d.pending) > 0 {
		b = append(d.pending, b...)
		d.pending = nil
	}
	var out strings.Builder
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			if stream && incompleteUTF8Tail(b[i:]) {
				d.pending = append([]byte(nil), b[i:]...)
				break
			}
			out.WriteRune(utf8.RuneError)
			i++
			continue
		}
		out.Write(b[i : i+size])
		i += size
	}
	return out.String()
}

// incompleteUTF8Tail reports whether b opens a well-formed UTF-8 sequence that
// the next chunk may still complete, as opposed to bytes that can never decode.
func incompleteUTF8Tail(b []byte) bool {
	var want int
	switch lead := b[0]; {
	case lead >= 0xF0 && lead <= 0xF4:
		want = 4
	case lead >= 0xE0 && lead <= 0xEF:
		want = 3
	case lead >= 0xC2 && lead <= 0xDF:
		want = 2
	default:
		return false
	}
	if len(b) >= want {
		return false
	}
	for _, c := range b[1:] {
		if c < 0x80 || c > 0xBF {
			return false
		}
	}
	return true
}

// ErrSniffTimeout is the head's own deadline expiring before a single byte
// arrived: the connection accepted the request and then said nothing. It is the
// one read that happens before any watchdog exists, so it carries its own
// deadline instead of hanging the turn.
var ErrSniffTimeout = errors.New("our-free-model: upstream sent no bytes before its deadline")

// ErrSniffAborted is the caller's cancellation arriving while the head was being
// read. It is deliberately not ctx.Err(): the caller has to tell a deliberate
// stop apart from a transport failure, and only the latter may be retried.
var ErrSniffAborted = errors.New("request aborted")

// Head is the sniffed front of one response body together with the reader that
// continues after it.
//
// CALLER CONTRACT: sniff, then ALWAYS replay. The bytes ReadHead spent deciding
// the shape are owed to the consumer and sit in the Head until they are handed
// over — Replay them into the stream reader (the SSE path) or read them out with
// ReadRemainder (the whole-body path). A Head that is neither replayed nor
// closed holds the upstream connection open.
type Head struct {
	body   io.ReadCloser
	chunks [][]byte
	done   bool
	closed bool
	text   string
	dec    byteDecoder
	spent  int
}

// Text is the decoded head. A trailing incomplete character is held back: it
// arrives with the next chunk, or is reported by ReadRemainder's flush.
func (h *Head) Text() string { return h.text }

// Done reports whether the body ended inside the head, in which case Text is
// the whole body.
func (h *Head) Done() bool { return h.done }

// Len is how many bytes the sniffer spent — the head that is owed to the
// consumer. The window is a limit on reads, not on bytes: the head stops at the
// first read at or past SniffBytes, so it never exceeds the window by more than
// one read.
func (h *Head) Len() int { return h.spent }

// Shape classifies the head; it is SniffBody over Text.
func (h *Head) Shape() Shape { return SniffBody(h.text) }

// ReadHead reads up to limit bytes off body without losing the rest of it.
//
// It stops as soon as the head says it is a stream: a short answer whose server
// keeps the connection open would otherwise sit here until the deadline, and
// everything already read would go with the cancelled connection — a complete
// turn reported as a retryable timeout. Chunks reach the decoder as they arrive,
// so neither a frame nor a multi-byte character is held back for the rest of the
// window.
//
// timeout bounds the wait for each read of the head; zero or less means no
// deadline. Cancelling ctx, or letting a read outlast its timeout, closes body
// and returns ErrSniffAborted or ErrSniffTimeout — no head is returned, so there
// is nothing left for the caller to replay. body is closed on those paths, which
// is also what makes the abandoned read return: nothing outlives the request.
func ReadHead(ctx context.Context, body io.ReadCloser, limit int, timeout time.Duration) (*Head, error) {
	h := &Head{body: body}
	if limit <= 0 {
		return h, nil
	}
	buf := make([]byte, limit)
	for h.spent < limit {
		n, err := readBounded(ctx, body, buf, timeout)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			h.chunks = append(h.chunks, chunk)
			h.spent += n
			h.text += h.dec.decode(chunk, true)
			if SniffBody(h.text) == ShapeSSE {
				return h, nil
			}
		}
		switch {
		case err == nil:
			continue
		case errors.Is(err, io.EOF):
			h.done = true
			return h, nil
		default:
			body.Close()
			return nil, err
		}
	}
	return h, nil
}

// ReadRemainder reads the rest of a body that is not a stream, as text.
//
// It continues on the decoder the head used, so a character split across the
// sniff boundary still decodes, and it flushes that decoder at the end. A head
// that is already Done returns its own text.
//
// The source gives the remainder no deadline of its own — the head is the one
// read that needs one — so ctx is the only way out: cancelling closes the body
// and returns ErrSniffAborted, leaving nothing running behind it.
func (h *Head) ReadRemainder(ctx context.Context) (string, error) {
	text := h.text
	if !h.done {
		buf := make([]byte, SniffBytes)
		for {
			n, err := readBounded(ctx, h.body, buf, 0)
			if n > 0 {
				text += h.dec.decode(buf[:n], true)
			}
			switch {
			case err == nil:
				continue
			case errors.Is(err, io.EOF):
				h.done = true
			default:
				h.body.Close()
				return "", err
			}
			break
		}
	}
	return text + h.dec.decode(nil, false), nil
}

// Close releases the body without replaying the head, for a shape the caller
// throws away entirely. It is a no-op once the body has ended, and must not race
// with an in-flight Replay — a caller either replays a head or closes it.
func (h *Head) Close() error {
	if h.closed || h.done {
		h.closed = true
		return nil
	}
	h.closed = true
	return h.body.Close()
}

// HeadStream is the byte stream Replay hands to a consumer: the already-read
// head first, then the rest of the body. It is the Go side of the source's
// replayed async generator — the head's bytes are not dropped, so a frame the
// sniffer saw is a frame the consumer sees, and the cancel the generator
// exposes as a property is a method here so a caller can stop delivery without
// waiting for a pending read.
type HeadStream struct {
	head      *Head
	idx       int
	chunk     []byte
	off       int
	buf       []byte
	err       error
	finished  bool
	cancelled bool
}

// Replay turns a sniffed head back into one byte stream, its own bytes first.
// Every byte the sniffer read reaches the consumer exactly once and in order,
// whether it was part of the head or arrives later.
func (h *Head) Replay() *HeadStream {
	return &HeadStream{head: h, finished: h.done, buf: make([]byte, SniffBytes)}
}

// Read yields the head's bytes and then the body's. A read failure at the end of
// the body is reported after the bytes that came with it, so closing costs the
// answer nothing. After Cancel it reports io.EOF.
func (s *HeadStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.cancelled {
		return 0, io.EOF
	}
	for {
		if s.off < len(s.chunk) {
			n := copy(p, s.chunk[s.off:])
			s.off += n
			return n, nil
		}
		if s.idx < len(s.head.chunks) {
			s.chunk, s.off = s.head.chunks[s.idx], 0
			s.idx++
			continue
		}
		if s.finished {
			if s.err != nil {
				err := s.err
				s.err = nil
				return 0, err
			}
			return 0, io.EOF
		}
		n, err := s.head.body.Read(s.buf)
		if n > 0 {
			s.chunk, s.off = s.buf[:n], 0
			if err != nil {
				s.finished = true
				if !errors.Is(err, io.EOF) {
					s.err = err
				}
			}
			continue
		}
		if err != nil {
			s.finished = true
			if !errors.Is(err, io.EOF) {
				s.err = err
			}
		}
	}
}

// Cancel stops delivery and closes the underlying body, so a read that is
// waiting on the peer settles instead of holding the caller — the failure mode
// where a pending read never resolves while the peer keeps the connection open.
// It is a no-op on a body that has already ended, and idempotent; the bodies this
// lane hands over tolerate being closed twice, so a caller may also Close the
// Head unconditionally.
func (s *HeadStream) Cancel() error {
	if s.cancelled {
		return nil
	}
	s.cancelled = true
	if s.finished {
		return nil
	}
	s.finished = true
	return s.head.body.Close()
}

// readBounded performs one read off body that also honours ctx and the head's
// deadline.
//
// The read itself cannot be called off, so it runs in its own goroutine and is
// abandoned when ctx is cancelled or the deadline passes; the caller closes body
// on the way out, which is what makes that abandoned read return. The result
// channel is buffered so the goroutine is never left blocked on the way out.
func readBounded(ctx context.Context, body io.Reader, buf []byte, timeout time.Duration) (int, error) {
	if ctx.Err() != nil {
		return 0, ErrSniffAborted
	}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := body.Read(buf)
		done <- result{n: n, err: err}
	}()
	var expired <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		expired = timer.C
	}
	select {
	case r := <-done:
		return r.n, r.err
	case <-ctx.Done():
		return 0, ErrSniffAborted
	case <-expired:
		return 0, ErrSniffTimeout
	}
}
