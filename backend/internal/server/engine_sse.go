package server

// Plain SSE plumbing every relay shares: relayReadLoop (line pump), lineChunk
// (frame or terminal send), keepaliveInterval (liveness cadence), plus the
// relayStats/usageTotalTokens accounting used by all wire relays.

import (
	"bufio"
	"context"
	"freelane/backend/internal/convert"
	"io"
	"sync"
	"time"
)

// relayStats accumulates per-response relay counters for logging.
type relayStats struct {
	chunks int
	bytes  int
	// usageTokens is the upstream usage total of the completed chat (the
	// final usage block), fed to the pool spend ledger once per successful
	// completion (#122). 0 when the stream carried no usage.
	usageTokens int64
	// usageInput/usageOutput/usageCached/usageReasoning split the usage
	// total above for the token usage log: prompt/input tokens,
	// completion/output tokens, cache-read input tokens, and reasoning
	// output tokens. Captured from the same final usage block via setUsage
	// (usage_record.go); zero when the stream carried no usage.
	usageInput     int64
	usageOutput    int64
	usageCached    int64
	usageReasoning int64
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
	// chatCore legalizes wire-illegal/duplicate names on the request
	// (ToolMapper.ToUpstream), so every relay must map them BACK before
	// writing. Zero value = identity.
	toolMap convert.ToolMapper
	// responsesEcho carries the client's Responses request parameters to
	// echo on the response object skeleton (store/tools/tool_choice/...),
	// matching OpenAI's echo semantics. Set by handleResponses; nil =
	// OpenAI defaults (tests drive relays with &relayStats{}).
	responsesEcho map[string]any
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
