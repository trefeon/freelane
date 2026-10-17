// Ported from backend/internal/server/engine_sse.go (M0 slice 6).
// Ported from backend/internal/server/stream_shared.go (M0 slice 6).
// Ported from backend/internal/server/middleware_logs.go (M0 slice 6).

// Plain SSE plumbing every relay shares: relayReadLoop (line pump), lineChunk
// (frame or terminal send), keepaliveInterval (liveness cadence), the
// relayStats/usageTotalTokens accounting used by all wire relays, the req_id
// context plumbing and the shared stream-relay prologue
// (newStreamRelay/maybeKeepalive/flushCoalesced).

package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"freelane/app/internal/convert"
)

// relayStats accumulates per-response relay counters for logging.
type relayStats struct {
	chunks int
	bytes  int
	// usageTokens is the upstream usage total of the completed chat (the
	// final usage block), fed to the pool spend ledger once per successful
	// completion (#122). 0 when the stream carried no usage.
	usageTokens int64
	// servedModel is the model this request's lane is actually bound to
	// (ModelDef.ID — the upstream id; fallbacks included). Set by laneChat
	// before the relay runs. It is the TRUTH channel: X-Freelane-Served-Model,
	// the usage records and the log lines carry it. Empty when a relay is
	// driven directly by a test with no lane.
	servedModel string
	// requestedModel is the model id the CLIENT asked for (resolved:
	// lanes.ResolveModel strips effort tags / context markers before lookup).
	// The response body's model field echoes THIS id — a client that asked
	// for `kilo/...` or a short alias sees its own id back, not the lane's
	// upstream spelling. Empty falls back to servedModel.
	requestedModel string
	// aborted marks a relay that never reached its clean-EOF terminal frame:
	// the upstream stream died mid-relay (write error / scan error), the
	// client went away (ctx done), or a non-streaming drain failed before
	// WriteHeader(200). Every relay sets it on its early returns and leaves
	// it false on the clean-EOF return; chatCore surfaces it as aborted=true
	// on the "chat done" line (omitted when clean). Log-only: it never feeds
	// release/abandon decisions.
	aborted bool
	// toolMap restores the client's own tool names on the response paths:
	// the request leg legalizes wire-illegal/duplicate names on the request
	// (convert.ToolMapper.ToUpstream via NormalizeRequestMappedOpts), so
	// every relay must map them BACK before writing. Zero value = identity.
	toolMap convert.ToolMapper
	// M0 slice 6: the usage-log split fields (usageInput/usageOutput/
	// usageCached/usageReasoning, built by usageSplitTokens in usage_record.go
	// whose consumer depends on the deferred dashboard slice) and the
	// responsesEcho carrier field (Responses relay slice) are omitted here;
	// each lands with its consumer slice
	// (the toolMap field landed with M0 slice 9).
}

// displayModel is the model id the client sees in response bodies (chat
// chunks + completion object, Anthropic message_start/message, Responses
// object): the client-requested id when known, else the served (upstream)
// id. The upstream truth stays on X-Freelane-Served-Model, the usage
// records and the log lines.
func (rs *relayStats) displayModel() string {
	if rs.requestedModel != "" {
		return rs.requestedModel
	}
	return rs.servedModel
}

// usageTotalTokens extracts the token total from a chat usage object
// (total_tokens, falling back to prompt+completion). Returns 0 when absent.
// Feeds the per-token spend ledger (#122).
func usageTotalTokens(usage any) int64 {
	u, ok := usage.(map[string]any)
	if !ok || u == nil {
		return 0
	}
	if total, ok := intOf(u["total_tokens"]); ok && total > 0 {
		return total
	}
	prompt, _ := intOf(u["prompt_tokens"])
	completion, _ := intOf(u["completion_tokens"])
	return prompt + completion
}

// setUsage records the upstream usage block on the relay stats: the ledger
// total via usageTotalTokens (unchanged #122 behavior). Only adopts a real
// usage block — "usage":null must not zero a previously captured total.
// Callers already nil-guard; the guard here keeps direct calls safe too.
// M0 slice 6: the legacy method's usage-log split assignments
// (usageInput/usageOutput/usageCached/usageReasoning via usageSplitTokens,
// usage_record.go) are omitted — that split log's consumer is deferred.
func (s *relayStats) setUsage(usage any) {
	if usage == nil {
		return
	}
	if _, ok := usage.(map[string]any); !ok {
		return
	}
	s.usageTokens = usageTotalTokens(usage)
}

// intOf extracts an int64 from a JSON-decoded number value. Ported together
// with usageTotalTokens (legacy home: anthropic_stream.go); the Anthropic
// relay slice reuses it.
func intOf(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case int:
		return int64(n), true
	case int64:
		// openAIUsageToAnthropic stores int64 values (never json-decoded
		// float64); without this case the Anthropic usage translation
		// silently dropped output_tokens/cache fields downstream.
		return n, true
	}
	return 0, false
}

// keepaliveInterval is how long the relay may go without writing a frame
// to the client before it emits an SSE keepalive frame (comment on the
// OpenAI-compatible wires, event: ping on the Anthropic wire) to hold the
// connection open. Long upstream reasoning pauses produce no chunks, and
// proxies/clients may treat silence as a dead connection. The timer keys
// on client writes only: dropped upstream comment/junk lines never count
// as liveness (#161). A var (not const) so tests can shrink it.
//
// The 15s cadence must stay below every client chunk/idle timeout: harness
// stall detectors abort a stream that merely goes silent even when keepalive
// frames are tolerated — kilocode's per-chunk SSE idle timeout (chunkTimeout,
// when configured; reference/agents/kilocode/WIRE-NOTES.md aisdk.ts:54-82)
// and codex's 5-minute stream idle timeout (reference/agents/codex/
// WIRE-NOTES.md). At 15s two orphan keepalives always land inside a 30s+
// window, so a keepalive-only gap can never trip one.
var keepaliveInterval = 15 * time.Second

// scannerBufPool recycles the 64KiB initial bufio.Scanner buffers across
// streams: every relayReadLoop and drainUpstream otherwise pins 64KiB for
// its whole lifetime. The scanner grows by reallocation when a line exceeds
// the initial buffer, so the pooled slice itself is never resized and is
// always safe to return.
var scannerBufPool = sync.Pool{New: func() any {
	b := make([]byte, 64*1024)
	return &b
}}

// lineBufPool recycles the per-line copies relayReadLoop hands to the relay
// loop: the relay returns each buffer via recycleLineChunk once its chunk
// is written (or dropped). The pool holds *[]byte, never []byte: a slice
// header boxed into an any costs an allocation on every Put, which would
// erase the saving; a pointer fits the interface word for free.
var lineBufPool = sync.Pool{New: func() any {
	b := make([]byte, 0, 512)
	return &b
}}

// maxPooledLineBytes caps the buffer capacity retained in lineBufPool:
// ordinary SSE lines are a few hundred bytes; tool-argument fragments can
// run to kilobytes but rarely past this.
const maxPooledLineBytes = 8 * 1024

// getLine returns a copy of src for the relay loop plus its pooled backing
// store (nil when src bypassed the pool as oversized). The caller threads
// pbuf through lineChunk so recycleLineChunk can return it.
//
// A pooled buffer that is too small GROWS rather than being returned: the
// pool only ever mints a small buffer, so refusing to grow would leave the
// whole band between the initial size and maxPooledLineBytes paying a fresh
// allocation per line — exactly the tool-argument fragments the cap exists to
// cover. Growth happens at most once per buffer (the grown buffer is reused
// thereafter), and recycleLineChunk drops anything over the cap, so retention
// stays bounded.
func getLine(src []byte) (line []byte, pbuf *[]byte) {
	if len(src) <= maxPooledLineBytes {
		bp := lineBufPool.Get().(*[]byte)
		if cap(*bp) < len(src) {
			*bp = make([]byte, 0, len(src))
		}
		*bp = append((*bp)[:0], src...)
		return *bp, bp
	}
	return append([]byte(nil), src...), nil
}

// recycleLineChunk returns a getLine buffer to the pool. Buffers from any
// other source (oversized lines, terminal sends with nil pbuf) are dropped
// for the GC: missing a Put only loses a reuse, never correctness — and
// unlike value-boxed pooling, a GC-cleared pool can never cost MORE than
// a fresh allocation.
func recycleLineChunk(lc lineChunk) {
	bp := lc.pbuf
	if bp == nil {
		return
	}
	if cap(*bp) > maxPooledLineBytes {
		return
	}
	*bp = (*bp)[:0]
	lineBufPool.Put(bp)
}

// lineChunk is one upstream SSE line or the terminal send. done is set only
// on the clean-EOF send (a real empty line also arrives as line==nil, so the
// terminal state must be explicit, not inferred from a nil slice). pbuf is
// the pooled backing store for line (nil for oversized lines and terminal
// sends); the relay returns it via recycleLineChunk.
type lineChunk struct {
	line []byte
	pbuf *[]byte
	err  error
	done bool
}

// maxStreamLine caps one upstream SSE line the scanner will buffer. Ported
// from backend/internal/server/server_init.go (M0 slice 6); it lives here in
// this slice because relayReadLoop is its only landed consumer.
const maxStreamLine = 16 << 20

// relayReadLoop drains r line by line onto ch, stopping when the stream
// ends or ctx is canceled. The final send carries done (clean EOF) or the
// terminal read error; on cancellation the goroutine exits without sending
// (the request context cancellation closes the upstream body read, so Scan
// returns promptly).
func relayReadLoop(ctx context.Context, r io.Reader, ch chan<- lineChunk) {
	raw := scannerBufPool.Get().(*[]byte)
	defer scannerBufPool.Put(raw)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(*raw, maxStreamLine)
	for scanner.Scan() {
		line, pbuf := getLine(scanner.Bytes())
		select {
		case ch <- lineChunk{line: line, pbuf: pbuf}:
		case <-ctx.Done():
			recycleLineChunk(lineChunk{line: line, pbuf: pbuf})
			return
		}
	}
	var terminal lineChunk
	if err := scanner.Err(); err != nil {
		terminal = lineChunk{err: err}
	} else {
		terminal = lineChunk{done: true}
	}
	select {
	case ch <- terminal:
	case <-ctx.Done():
	}
}

// --- Correlation IDs ---

// reqIDKey carries the per-request correlation id (req_id) through the
// request context. The key type is unexported so only this package can
// read/write it; the upstream client threads the same id a second way (via
// ChatOptions.RequestID) for its do()/retry log lines.
type reqIDKey struct{}

// reqIDFrom returns the request's correlation id, or "" when the request
// did not pass through the access wrapper (direct handler calls in tests).
func reqIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(reqIDKey{}).(string)
	return id
}

// --- shared stream-relay prologue (issue #247) ---

// newStreamRelay performs the prologue every streaming relay shares: SSE
// headers, the flusher check, WriteHeader(200), the ": connecting" grace
// flush, the keepalive ticker, the upstream line channel with its read
// loop, and the client-write clock. Only the keepalive frame text differs
// per protocol (maybeKeepalive carries it). ok is false when the response
// writer cannot flush; callers log the warning and return.
func newStreamRelay(ctx context.Context, w http.ResponseWriter, r io.Reader) (flusher http.Flusher, keepalive *time.Ticker, lines <-chan lineChunk, lastWrite *time.Time, ok bool) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Content-Type-Options", "nosniff")
	flusher, ok = w.(http.Flusher)
	if !ok {
		return nil, nil, nil, nil, false
	}
	w.WriteHeader(http.StatusOK)

	// The official CLI client treats a ": connecting" comment as the signal
	// that headers have flushed and the stream is live (grace flush): write
	// it before relaying anything so a client-side timeout can never fire
	// during a long upstream admission pause. Comment frames are ignored by
	// SSE parsers.
	_, _ = io.WriteString(w, ": connecting\n\n")
	flusher.Flush()

	keepalive = time.NewTicker(keepaliveInterval)
	// Buffered channel decouples upstream read-ahead from downstream
	// Write+Flush syscall latency: the scanner can keep filling while the
	// client socket drains, so a slow WAN client never stalls the upstream
	// producer and upstream burst never stalls on a single Flush. 64 is
	// enough for a full streaming window without blocking (chat streams
	// burst ~70-120 deltas/s).
	ch := make(chan lineChunk, 64)
	go relayReadLoop(ctx, r, ch)
	now := time.Now()
	return flusher, keepalive, ch, &now, true
}

// streamErrorAttrs builds the structured attributes for a mid-stream death
// (upstream read failure after WriteHeader(200)): the downstream access
// line keeps status 200, so without req_id + relay progress (chunks/bytes/
// elapsed) the failure is uncorrelated noise. req_id rides the request
// context (chatCore stamps it); relays driven directly in tests carry none
// and omit the key.
func streamErrorAttrs(ctx context.Context, chatStart time.Time, stats *relayStats, err error) []any {
	attrs := []any{
		"err", err,
		"elapsed_ms", time.Since(chatStart).Milliseconds(),
		"chunks", stats.chunks,
		"bytes", stats.bytes,
	}
	if reqID := reqIDFrom(ctx); reqID != "" {
		attrs = append(attrs, "req_id", reqID)
	}
	return attrs
}

// maybeKeepalive writes the protocol's keepalive frame when the relay has
// been silent past keepaliveInterval, advancing the client-write clock. The
// three relays select on the same ticker; the frame text is the only
// difference ("event: ping" carries the SSE event name for the Anthropic /
// Responses surfaces, plain comments elsewhere). Returns true when written.
func maybeKeepalive(w http.ResponseWriter, flusher http.Flusher, lastWrite *time.Time, frame string) bool {
	if time.Since(*lastWrite) < keepaliveInterval {
		return false
	}
	_, _ = io.WriteString(w, frame)
	*lastWrite = time.Now()
	flusher.Flush()
	return true
}

// flushCoalesced flushes the client stream unless more upstream lines are
// already queued: during a token burst the loop drains every pending line
// into the socket buffer first and pays one Flush per batch instead of one
// per chunk. When the queue is empty (interactive single-token pacing) it
// flushes immediately, so per-token latency never waits for a batch. The
// relay loop outpaces upstream arrival by ~1000x (µs vs ms), so the queue
// is empty on almost every chunk and the only skipped flushes are the ones
// a burst made redundant — starvation is impossible in practice, and every
// terminal path flushes explicitly.
func flushCoalesced(flusher http.Flusher, lines <-chan lineChunk) {
	if len(lines) == 0 {
		flusher.Flush()
	}
}
