// Ported from backend/internal/server/openai_chunk_pipeline.go (M0 slice 6).
// Ported from backend/internal/server/stream_shared.go (M0 slice 6).

package gateway

// relayStream's per-chunk rewrite gauntlet, restructured as ONE
// parse-mutate-marshal pipeline (issue #249): a chunk is unmarshalled once,
// chained through map-level rewrites in fixed order, and marshalled once at
// the end. Chunks the pipeline leaves untouched keep their exact bytes
// (the byte-preserving fast path). All per-stream state lives in one
// rewriter struct so a fourth relay cannot copy a half of it.

import (
	"encoding/json"

	"freelane/app/internal/convert"
)

// chunkRewriter owns the per-stream chunk state and the ordered rewrite
// pipeline shared by relayStream's chunk loop.
type chunkRewriter struct {
	stats *relayStats

	// XML tool-call extraction state.
	xmlExtractor *convert.XMLToolCallExtractor
	xmlCallIndex int
	xmlCallsSeen bool

	// seenNativeToolCalls records that this stream relayed a named NATIVE
	// tool call (recorded before the XML feed appends synthetic fragments).
	// The XML-flush terminal repair only flips a "stop" finish when the
	// extracted calls are the sole delivery.
	seenNativeToolCalls bool

	// Stream identity / capture state (also consumed at terminal time).
	streamModel      string
	xmlStreamID      string
	roleSent         bool
	lastFinishReason string

	toolIDsMap      map[string]bool
	toolIDs         []string
	streamToolCalls map[int]*streamToolAcc
	reasoningParts  []string
	contentParts    []string
}

func newChunkRewriter(stats *relayStats) *chunkRewriter {
	return &chunkRewriter{
		stats:           stats,
		xmlExtractor:    &convert.XMLToolCallExtractor{},
		streamModel:     stats.displayModel(),
		toolIDsMap:      make(map[string]bool),
		streamToolCalls: make(map[int]*streamToolAcc),
	}
}

// rewrite runs the ordered pipeline over one sanitized chunk, whose decoded
// map the caller already holds (convert.SanitizeChunkMapped) — the second
// json.Unmarshal the relay used to perform here is gone. The returned bytes
// are the original clean bytes when the pipeline mutated nothing (or the
// chunk decoded empty) so untouched frames keep their exact bytes.
func (cr *chunkRewriter) rewrite(clean []byte, chunk map[string]any) []byte {
	if len(chunk) == 0 {
		return clean
	}
	mutated := false

	// 1. Record native tool-call delivery BEFORE the XML feed appends
	// synthetic ones: the flush repair below distinguishes an XML-only
	// turn from one that already delivered a native call.
	if !cr.seenNativeToolCalls {
		cr.seenNativeToolCalls = hasNamedNativeToolCall(chunk)
	}

	// 2. Extract XML-embedded tool calls from delta.content (streaming
	// parity with the accumulator's Finish): feed each content fragment
	// through the extractor, withhold text inside a candidate block, and
	// relay completed calls as native tool_calls fragments appended after
	// any native ones.
	mutatedFeed, appended := cr.feedXMLStage(chunk)
	mutated = mutatedFeed || mutated
	if appended {
		cr.xmlCallsSeen = true
	}

	// 3. Restore client tool names: fragments carrying a legalized wire name
	// must read the CLIENT's name on the wire.
	if cr.stats.toolMap.Len() > 0 && cr.stats.toolMap.FromUpstreamChunk(chunk) {
		mutated = true
	}

	// 4. finish_reason parity for extracted XML calls: upstream models that
	// emit XML tool calls in content terminate with finish_reason: "stop"
	// (they never emit native tool_calls). Flip it so clients see a
	// complete tool-call turn.
	if cr.xmlCallsSeen {
		mutated = flipFinishReason(chunk, "stop", "tool_calls") || mutated
	}

	// 5. Capture-only stages (never mutate the chunk): version-neutral
	// reads for the identity, cache and ledger state.
	cr.capture(chunk)
	// 6. Stamp the served model and ensure the first chunk carries role.
	mutated = rewriteChatChunkModelInChunk(chunk, cr.stats.displayModel()) || mutated
	mutated = ensureChatChunkRoleInChunk(chunk, &cr.roleSent) || mutated

	if !mutated {
		return clean
	}
	if b, err := json.Marshal(chunk); err == nil {
		return b
	}
	return clean
}

// hasNamedNativeToolCall reports whether the chunk carries a native
// delta.tool_calls entry with a function name (continuation fragments carry
// none).
func hasNamedNativeToolCall(chunk map[string]any) bool {
	rawChoices, _ := chunk["choices"].([]any)
	for _, raw := range rawChoices {
		choice, _ := raw.(map[string]any)
		if choice == nil {
			continue
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta == nil {
			continue
		}
		tcs, _ := delta["tool_calls"].([]any)
		for _, rtc := range tcs {
			tc, _ := rtc.(map[string]any)
			if tc == nil {
				continue
			}
			fn, _ := tc["function"].(map[string]any)
			if name, _ := fn["name"].(string); name != "" {
				return true
			}
		}
	}
	return false
}

// feedXMLStage runs the pipeline's XML stage: the shared map-path feed.
// M0 slice 6: the typed fast path's carried outcome (applyXMLFed, the
// xmlFed* fields) is omitted — lands with the typed-SSE slice; the map path
// is the only feeder, so the extractor is fed exactly once per chunk.
func (cr *chunkRewriter) feedXMLStage(chunk map[string]any) (mutated, appended bool) {
	return feedXMLToolCalls(cr.xmlExtractor, chunk, &cr.xmlCallIndex)
}

// flipFinishReason rewrites every choice's finish_reason from one value to
// another; returns whether anything changed.
func flipFinishReason(chunk map[string]any, from, to string) bool {
	changed := false
	if rawChoices, ok := chunk["choices"].([]any); ok {
		for _, raw := range rawChoices {
			choice, _ := raw.(map[string]any)
			if choice == nil {
				continue
			}
			if fr, ok := choice["finish_reason"].(string); ok && fr == from {
				choice["finish_reason"] = to
				changed = true
			}
		}
	}
	return changed
}

// capture reads stream identity, reasoning/content parts, usage and
// tool-call identity out of one chunk. It never mutates.
func (cr *chunkRewriter) capture(chunk map[string]any) {
	// Usage: the final chunk carries the usage block (or a usage-only chunk
	// with stream_options.include_usage); capture its total for the spend
	// ledger (#122) plus the split for the usage log. Only adopt a real
	// usage block: "usage":null or a chunk merely mentioning the key must
	// not zero the ledger.
	if u, ok := chunk["usage"]; ok && u != nil {
		cr.stats.setUsage(u)
	}
	if chunkModel, _ := chunk["model"].(string); chunkModel != "" && cr.streamModel == "" {
		cr.streamModel = chunkModel
	}
	if chunkID, _ := chunk["id"].(string); chunkID != "" {
		cr.xmlStreamID = chunkID
	}
	// Record the finish_reason the client actually sees (after the flip
	// above) for the XML-flush terminal repair.
	cr.captureFinishReason(chunk)
	cr.captureDelta(chunk)
}

func (cr *chunkRewriter) captureFinishReason(chunk map[string]any) {
	if rawChoices, ok := chunk["choices"].([]any); ok {
		for _, raw := range rawChoices {
			if choice, ok := raw.(map[string]any); ok {
				if fr, ok := choice["finish_reason"].(string); ok && fr != "" {
					cr.lastFinishReason = fr
				}
			}
		}
	}
}

func (cr *chunkRewriter) captureDelta(chunk map[string]any) {
	// Only choices[0], mirroring the structured capture the relay used
	// before the pipeline: chat streams carry one choice.
	rawChoices, _ := chunk["choices"].([]any)
	if len(rawChoices) == 0 {
		return
	}
	choice, _ := rawChoices[0].(map[string]any)
	if choice == nil {
		return
	}
	delta, _ := choice["delta"].(map[string]any)
	if delta == nil {
		return
	}
	if rc, ok := delta["reasoning_content"].(string); ok && rc != "" {
		cr.reasoningParts = append(cr.reasoningParts, rc)
	} else if rc, ok := delta["reasoning"].(string); ok && rc != "" {
		cr.reasoningParts = append(cr.reasoningParts, rc)
	} else if rc, ok := delta["thinking"].(string); ok && rc != "" {
		cr.reasoningParts = append(cr.reasoningParts, rc)
	}
	if c, ok := delta["content"].(string); ok && c != "" {
		cr.contentParts = append(cr.contentParts, c)
	}
	if tcs, ok := delta["tool_calls"].([]any); ok {
		for _, raw := range tcs {
			tc, _ := raw.(map[string]any)
			if tc == nil {
				continue
			}
			id, _ := tc["id"].(string)
			if id != "" && !cr.toolIDsMap[id] {
				cr.toolIDsMap[id] = true
				cr.toolIDs = append(cr.toolIDs, id)
			}
			idx := toolCallIndex(tc)
			acc := cr.streamToolCalls[idx]
			if acc == nil {
				acc = &streamToolAcc{}
				cr.streamToolCalls[idx] = acc
			}
			if id != "" && acc.id == "" {
				acc.id = id
			}
			fn, _ := tc["function"].(map[string]any)
			if name, _ := fn["name"].(string); name != "" && acc.name == "" {
				acc.name = name
			}
			if args, _ := fn["arguments"].(string); args != "" {
				acc.args.WriteString(args)
			}
		}
	}
}

// rewriteChatChunkModelInChunk is the map-level core of
// rewriteChatChunkModel.
func rewriteChatChunkModelInChunk(chunk map[string]any, served string) bool {
	if served == "" {
		return false
	}
	if cur, _ := chunk["model"].(string); cur == served {
		return false
	}
	if _, has := chunk["model"]; !has {
		return false // never inject into arbitrary frames
	}
	chunk["model"] = served
	return true
}

// ensureChatChunkRoleInChunk injects "role":"assistant" into the first relayed
// chunk's delta (choice 0) when the upstream omitted it. It is the map-level
// core of ensureChatChunkRole: idempotent per stream via roleSent.
func ensureChatChunkRoleInChunk(chunk map[string]any, roleSent *bool) bool {
	if *roleSent {
		return false
	}
	rawChoices, _ := chunk["choices"].([]any)
	if len(rawChoices) == 0 {
		return false
	}
	choice, _ := rawChoices[0].(map[string]any)
	if choice == nil {
		return false
	}
	delta, _ := choice["delta"].(map[string]any)
	if delta == nil {
		return false
	}
	if _, has := delta["role"]; !has {
		delta["role"] = "assistant"
		*roleSent = true
		return true
	}
	*roleSent = true
	return false
}

// toolCallIndex extracts one delta.tool_calls fragment's index from either a
// JSON-decoded chunk map (float64, the upstream wire shape) or a
// proxy-authored map (int, e.g. convert.ToolCallDeltaFragment appended by the
// XML feed). Capture and the reasoning-cache accumulation MUST use this: a
// float64-only assertion miskeys proxy-authored fragments as index 0, merging
// distinct calls' argument buffers and misattributing continuation fragments.
// bumpXMLCallIndex stays float64-only because its inputs are native wire
// entries (the feed appends synthetics only after the bump).
func toolCallIndex(tc map[string]any) int {
	switch i := tc["index"].(type) {
	case float64:
		return int(i)
	case int:
		return i
	case json.Number:
		if f, err := i.Float64(); err == nil {
			return int(f)
		}
	}
	return 0
}

// rewriteMapChunk runs the full map-path decode+rewrite for one upstream
// line: convert.SanitizeChunkMapped decodes it once and the rewriter's
// ordered pipeline mutates the map. M0 slice 6: the Options wiring
// (s.convertOptions) is omitted — convert.DefaultOptions() carries the
// legacy no-env defaults until the config slice supplies them.
func rewriteMapChunk(rw *chunkRewriter, line []byte) (clean []byte, drop bool) {
	clean, chunk, drop := convert.SanitizeChunkMapped(line, convert.DefaultOptions())
	if drop {
		return nil, true
	}
	return rw.rewrite(clean, chunk), false
}

// feedXMLToolCalls feeds one unmarshalled chat chunk through the stream's
// XML tool-call extractor and rewrites it in place: withheld block text is
// removed from delta.content (the key is dropped when empty) and completed
// calls are appended as native tool_calls fragments with per-stream
// sequential indexes so they cannot collide with upstream indexes. Existing
// native tool_calls fragments are left untouched. Returns whether the chunk
// map was mutated (the caller decides whether to re-marshal) and whether
// any extracted fragment was appended (the OpenAI relay's xmlCallsSeen
// signal feeds its terminal finish_reason flip).
func feedXMLToolCalls(xmlExtractor *convert.XMLToolCallExtractor, chunk map[string]any, xmlCallIndex *int) (mutated, appended bool) {
	changed := false
	rawChoices, _ := chunk["choices"].([]any)
	for _, raw := range rawChoices {
		choice, _ := raw.(map[string]any)
		if choice == nil {
			continue
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta == nil {
			continue
		}
		content, _ := delta["content"].(string)
		if content == "" {
			continue
		}
		tcs, _ := delta["tool_calls"].([]any)
		text, merged, textChanged, grew := convert.FeedXMLContent(xmlExtractor, xmlCallIndex, tcs, content)
		if textChanged {
			if text == "" {
				delete(delta, "content")
			} else {
				delta["content"] = text
			}
			changed = true
		}
		if grew {
			delta["tool_calls"] = merged
			appended = true
		}
	}
	return changed, appended
}

// drainXMLToolCalls releases any still-open XML candidate block at stream
// end. It returns the trailing scrubbed text and the completed calls as
// native tool_calls fragments (sequential synthetic indexes continuing the
// stream's counter). No-op result (empty text, no fragments) when nothing
// was buffered. Callers frame the protocol chunk themselves (each relay
// accumulates through its own path).
func drainXMLToolCalls(xmlExtractor *convert.XMLToolCallExtractor, xmlCallIndex *int) (string, []any) {
	ft, fc := xmlExtractor.Flush()
	if ft == "" && len(fc) == 0 {
		return "", nil
	}
	frags := make([]any, 0, len(fc))
	for _, call := range fc {
		frags = append(frags, convert.ToolCallDeltaFragment(*xmlCallIndex, call))
		*xmlCallIndex++
	}
	return ft, frags
}
