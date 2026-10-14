package lanewire

import (
	"bufio"
	"io"
	"net/http"
	"strings"
)

// maxSniffBytes bounds how far the stream reader looks ahead for the first
// frame. A lane that opens with a long preamble costs this many bytes, not a
// hang.
const maxSniffBytes = 64 << 10

// streamBody is a 200 response body guarded against an error frame delivered
// INSIDE the stream. A keyless lane is not obliged to fail with a status: a
// quota wall or an upstream fault can arrive as `data: {"error":…}` on an
// otherwise successful response, and relaying that verbatim would hand the
// client a stream that looks like a completed turn.
//
// The guard is a one-shot. The first frame is inspected before a single byte
// reaches the caller; if it is a refusal the upstream body is closed and the
// verdict is returned from the first Read. Everything after it is passed
// through untouched, so a healthy stream pays one buffered reader and no
// per-chunk parsing.
//
// Nothing read during the sniff is lost: the lines the sniff consumes are
// re-served from pending before the buffered reader takes over, so a healthy
// first frame reaches the relay byte for byte.
type streamBody struct {
	src     io.ReadCloser
	r       *bufio.Reader
	pending []byte
	lane    string
	model   string

	checked bool
	closed  bool
}

func newStreamBody(resp *http.Response, lane, model string) io.ReadCloser {
	return &streamBody{src: resp.Body, lane: lane, model: model}
}

func (s *streamBody) Read(p []byte) (int, error) {
	if s.closed {
		return 0, io.EOF
	}
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		return n, nil
	}
	if !s.checked {
		s.checked = true
		if err := s.sniff(); err != nil {
			s.close()
			return 0, err
		}
		if len(s.pending) > 0 {
			n := copy(p, s.pending)
			s.pending = s.pending[n:]
			return n, nil
		}
	}
	n, err := s.r.Read(p)
	if err == io.EOF {
		s.close()
	}
	return n, err
}

func (s *streamBody) Close() error {
	s.close()
	return nil
}

// sniff reads to the first SSE frame and classifies it. Every line it consumes
// is kept in pending so the caller still sees the whole stream.
func (s *streamBody) sniff() error {
	s.r = bufio.NewReader(s.src)
	for consumed := 0; consumed < maxSniffBytes; {
		line, err := s.r.ReadString('\n')
		consumed += len(line)
		s.pending = append(s.pending, line...)
		if payload, ok := dataPayload(line); ok {
			if refusal := streamFrameError([]byte(payload), s.lane, s.model); refusal != nil {
				s.pending = nil
				return refusal
			}
			return nil
		}
		if err != nil {
			// EOF or a read failure with no frame yet: hand the stream to the
			// caller as-is rather than guessing at a shape this reader does
			// not own.
			return nil
		}
	}
	return nil
}

func (s *streamBody) close() {
	if s.closed {
		return
	}
	s.closed = true
	_ = s.src.Close()
}

// dataPayload extracts the payload of an SSE `data:` line, and whether the
// line was one. Comment lines (`:`), event lines and blank lines are not
// payloads; `data: [DONE]` is a terminator, not an error.
func dataPayload(line string) (string, bool) {
	trimmed := strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(trimmed, "data:") {
		return "", false
	}
	payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "" || payload == "[DONE]" {
		return "", false
	}
	return payload, true
}
