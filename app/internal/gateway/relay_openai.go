// Ported from backend/internal/server/openai_stream.go (M0 slice 6).

package gateway

// OpenAI chat streaming translation: relayStream forwards sanitized upstream
// SSE lines with keepalive, XML tool-call extraction, served-model rewriting,
// client tool-name restore and reasoning capture. M0 slice 6 omissions, each
// noted at its site below: the typed SSE fast path and the reasoning-cache
// ingest — they land with the typed-SSE and reasoning-cache slices
// respectively.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"freelane/app/internal/convert"
)

// relayStream forwards sanitized upstream SSE lines to the client with
// per-chunk flushing, a ": connecting" grace-flush comment, a keepalive
// comment every keepaliveInterval of relay silence, a [DONE] terminator,
// and an error chunk (then DONE) when the upstream stream dies while the
// client context is still live.
func (s *Server) relayStream(ctx context.Context, w http.ResponseWriter, r io.Reader, stats *relayStats, chatStart time.Time) {
	flusher, keepalive, lines, lastWrite, ok := newStreamRelay(ctx, w, r)
	if !ok {
		s.logger.Warn("response writer does not support flushing")
		stats.aborted = true
		return
	}
	defer keepalive.Stop()

	// Issue #164: the stream's model identity is the proxy's served model
	// (lease.Model, fallbacks included) — synthetic XML-flush chunks and the
	// reasoning cache key on it. The upstream chunk echo only fills the
	// field when no lease drove the relay (direct unit-test calls).
	//
	// All per-chunk rewrite state lives in the chunk pipeline (issue #249):
	// one shared decode (convert.SanitizeChunkMapped), a chain of map-level
	// rewrites, one marshal, with the byte-preserving fast path for
	// untouched chunks.
	rw := newChunkRewriter(stats)

	// writeSynthetic frames one proxy-authored chunk (the XML flush) through
	// the same counting/flush path relayed upstream frames take.
	writeSynthetic := func(chunk map[string]any) bool {
		b, err := json.Marshal(chunk)
		if err != nil {
			return false
		}
		n, err := convert.WriteSSE(w, b)
		if err != nil {
			s.logger.Debug("stream write failed", "err", err)
			return false
		}
		stats.chunks++
		stats.bytes += n
		*lastWrite = time.Now()
		flusher.Flush()
		return true
	}

	// emitXMLFlush releases anything the XML extractor still holds at
	// stream end (Flush) as one synthetic chunk through the normal frame
	// path: completed calls inside a never-closed block still become native
	// fragments, and dangling tags are scrubbed from the released text.
	emitXMLFlush := func() {
		ft, frags := drainXMLToolCalls(rw.xmlExtractor, &rw.xmlCallIndex)
		if ft == "" && len(frags) == 0 {
			return
		}
		delta := make(map[string]any, 2)
		if !rw.roleSent {
			// A flush chunk may be the stream's first frame (upstream sent
			// no relayable chunk before EOF): it must open with the role.
			delta["role"] = "assistant"
			rw.roleSent = true
		}
		if ft != "" {
			delta["content"] = ft
			rw.contentParts = append(rw.contentParts, ft)
		}
		if len(frags) > 0 {
			delta["tool_calls"] = frags
			rw.xmlCallsSeen = true
		}
		streamID := rw.xmlStreamID
		if streamID == "" {
			streamID = "chatcmpl-flush"
		}
		chunk := map[string]any{
			"id":      streamID,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   rw.streamModel,
			"choices": []any{map[string]any{"index": 0, "delta": delta}},
		}
		// Restore client tool names: the synthetic flush chunk carries
		// legalized wire names extracted from XML; the client dispatches on
		// its own declared names, so the flush path must run the same
		// restore the normal chunk path does.
		if stats.toolMap.Len() > 0 {
			stats.toolMap.FromUpstreamChunk(chunk)
		}
		if !writeSynthetic(chunk) {
			return
		}
		// Tool calls flushed from an unclosed XML block arrive AFTER the
		// terminal chunk, so the in-loop stop->tool_calls flip (keyed on
		// xmlCallsSeen at terminal time) never fired for them: the client
		// already saw finish_reason "stop" and would end a turn that
		// carried fully-delivered extracted calls. Append a synthetic
		// empty-delta terminal chunk reading "tool_calls" so the stream
		// ends consistent with the relayed calls — only when the extracted
		// calls are the sole delivery (no native tool-call fragments,
		// mirroring relayJSON's guard) and the upstream reason was "stop"
		// ("length" stays honest).
		if rw.xmlCallsSeen && rw.lastFinishReason == "stop" && !rw.seenNativeToolCalls {
			writeSynthetic(map[string]any{
				"id":      streamID,
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   rw.streamModel,
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
		}
	}

	for {
		select {
		case <-ctx.Done():
			stats.aborted = true
			return
		case <-keepalive.C:
			maybeKeepalive(w, flusher, lastWrite, ": keepalive\n\n")
		case lc := <-lines:
			if lc.err != nil {
				stats.aborted = true
				if ctx.Err() == nil {
					emitXMLFlush()
					s.logger.Warn("upstream stream error", streamErrorAttrs(ctx, chatStart, stats, lc.err)...)
					_, _ = w.Write(convert.ErrorChunk("upstream stream interrupted: "+lc.err.Error(), "upstream_stream_error"))
					_, _ = w.Write(convert.DONE)
					flusher.Flush()
				}
				// M0 slice 6: the reasoning-cache ingest
				// (ingestStreamReasoning) is omitted — lands with the
				// reasoning-cache slice.
				return
			}
			if lc.done {
				// Clean end of stream (EOF is not a scanner error).
				emitXMLFlush()
				_, _ = w.Write(convert.DONE)
				flusher.Flush()
				// M0 slice 6: the reasoning-cache ingest
				// (ingestStreamReasoning) is omitted — lands with the
				// reasoning-cache slice.
				return
			}
			// M0 slice 6: the typed fast path (convert.TryFastChunk +
			// chunkRewriter.rewriteFast) is omitted — lands with the
			// typed-SSE slice; every line takes the map path below.
			clean, dropped := rewriteMapChunk(rw, lc.line)
			if dropped {
				// Non-chunk lines (upstream comments, junk frames) are never
				// relayed and must NOT advance the keepalive timer: the
				// client sees only real frames, so a steady dribble of
				// upstream comments would starve it of liveness signals
				// indefinitely (#161).
				recycleLineChunk(lc)
				continue
			}
			// M0 slice 6: the first-chunk upstream-TTFB phase timing
			// (phasetiming) is omitted — lands with the phasetiming slice.
			n, err := convert.WriteSSE(w, clean)
			// clean (and the line it aliases) is fully consumed by the
			// write above: return the buffer to the pool.
			recycleLineChunk(lc)
			if err != nil {
				stats.aborted = true
				s.logger.Debug("stream write failed", "err", err)
				return
			}
			stats.chunks++
			stats.bytes += n
			*lastWrite = time.Now()
			flushCoalesced(flusher, lines)
		}
	}
}

// streamToolAcc accumulates one upstream tool call's identity across its
// streamed fragments: the first fragment carries the id and function name,
// later fragments append argument bytes.
type streamToolAcc struct {
	id   string
	name string
	args strings.Builder
}
