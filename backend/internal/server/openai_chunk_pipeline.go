package server

// relayStream's per-chunk rewrite gauntlet, restructured as ONE
// parse-mutate-marshal pipeline (issue #249): a chunk is unmarshalled once,
// chained through map-level rewrites in fixed order, and marshalled once at
// the end. Chunks the pipeline leaves untouched keep their exact bytes
// (the byte-preserving fast path). All per-stream state lives in one
// rewriter struct so a fourth relay cannot copy a half of it.

import (
	"encoding/json"
	"freelane/backend/internal/convert"
)

// chunkRewriter owns the per-stream chunk state and the ordered rewrite
// pipeline shared by relayStream's chunk loop.
type chunkRewriter struct {
	stats *relayStats

	// XML tool-call extraction state.
	xmlExtractor *convert.XMLToolCallExtractor
	xmlCallIndex int
	xmlCallsSeen bool
	// xmlFed* carries a typed fast-path extractor outcome for the map
	// fallback: the struct path feeds the extractor exactly once, so the
	// map rewrite must apply the carried outcome instead of re-feeding
	// (a second feed would duplicate calls and corrupt pending state).
	xmlFedActive      bool
	xmlFedTextChanged bool
	xmlFedText        string
	xmlFedFrags       []any
	xmlFedAppended    bool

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

// feedXMLStage runs the pipeline's XML stage: the carried fast-path outcome
// when the typed path already fed this chunk's content, otherwise the
// shared map-path feed.
func (cr *chunkRewriter) feedXMLStage(chunk map[string]any) (mutated, appended bool) {
	if cr.xmlFedActive {
		return cr.applyXMLFed(chunk)
	}
	return feedXMLToolCalls(cr.xmlExtractor, chunk, &cr.xmlCallIndex)
}

// applyXMLFed applies a typed fast-path extractor outcome to the map
// chunk's choices[0] delta (the fast path only runs single-choice chunks,
// and the map decodes the same bytes, so choices[0] is the fed delta).
// Consumes the carried outcome.
func (cr *chunkRewriter) applyXMLFed(chunk map[string]any) (mutated, appended bool) {
	if !cr.xmlFedActive {
		return false, false
	}
	cr.xmlFedActive = false
	textChanged, appended := cr.xmlFedTextChanged, cr.xmlFedAppended
	text, frags := cr.xmlFedText, cr.xmlFedFrags
	cr.xmlFedTextChanged, cr.xmlFedAppended = false, false
	cr.xmlFedText, cr.xmlFedFrags = "", nil
	rawChoices, _ := chunk["choices"].([]any)
	if len(rawChoices) == 0 {
		return false, false
	}
	choice, _ := rawChoices[0].(map[string]any)
	if choice == nil {
		return false, false
	}
	delta, _ := choice["delta"].(map[string]any)
	if delta == nil {
		return false, false
	}
	if textChanged {
		if text == "" {
			delete(delta, "content")
		} else {
			delta["content"] = text
		}
	}
	if appended {
		delta["tool_calls"] = frags
	}
	return textChanged, appended
}

// rewriteFast runs the typed fast-path over one text chunk: the shared XML
// feed (single-feed, state advances exactly as the map path) plus the
// no-op verifications and capture, without any map decode. Returns the
// verbatim clean bytes on success, or nil to decline: the caller falls
// back to the map path, which picks up a fed XML outcome via applyXMLFed
// instead of re-feeding. A nil return never consumed anything the map path
// needs — extractor state is shared, capture fields are re-derivable.
func (cr *chunkRewriter) rewriteFast(fc convert.FastChunk) []byte {
	// First chunk may need role injection → map path.
	if !cr.roleSent {
		return nil
	}
	// Served-model stamp divergence → map path rewrites.
	if want := cr.stats.displayModel(); want != "" && fc.Model != want {
		return nil
	}
	// The extracted-call finish flip acts on terminal chunks without
	// tool_calls: only a "stop" finish flips.
	if cr.xmlCallsSeen && fc.FinishReason == "stop" {
		return nil
	}
	// XML feed through the shared extractor: the only stage with
	// cross-chunk state on the text path. Non-identity outcomes decline
	// with the outcome carried for the map fallback.
	if fc.HasContent {
		text, merged, textChanged, grew := convert.FeedXMLContent(cr.xmlExtractor, &cr.xmlCallIndex, nil, fc.Content)
		if textChanged || grew {
			cr.xmlFedActive = true
			cr.xmlFedTextChanged = textChanged
			cr.xmlFedText = text
			cr.xmlFedFrags = merged
			cr.xmlFedAppended = grew
			return nil
		}
	}
	// Capture (mirrors capture() for the fast subset: no usage, error, or
	// tool_calls can be present — the pre-scan and shape checks exclude
	// them, and the model/id/finish/content/reasoning reads match the
	// map path's nonempty-string conditions exactly).
	if fc.Model != "" && cr.streamModel == "" {
		cr.streamModel = fc.Model
	}
	if fc.ID != "" {
		cr.xmlStreamID = fc.ID
	}
	if fc.FinishReason != "" {
		cr.lastFinishReason = fc.FinishReason
	}
	if fc.HasReasoning {
		cr.reasoningParts = append(cr.reasoningParts, fc.Reasoning)
	}
	if fc.HasContent {
		cr.contentParts = append(cr.contentParts, fc.Content)
	}
	return fc.Clean
}

// rewriteMapChunk runs the full map-path decode+rewrite for one upstream
// line: the fallback when TryFastChunk declines or rewriteFast declines.
// A fed XML outcome rides the rewriter into rewrite(), which applies it
// instead of re-feeding the extractor.
func (s *Server) rewriteMapChunk(rw *chunkRewriter, line []byte) (clean []byte, drop bool) {
	clean, chunk, drop := convert.SanitizeChunkMapped(line, s.convertOptions())
	if drop {
		return nil, true
	}
	return rw.rewrite(clean, chunk), false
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

// ensureChatChunkRoleInChunk is the map-level core of ensureChatChunkRole:
// inject "role":"assistant" into the first relayed chunk's delta (choice 0)
// when the upstream omitted it. Idempotent per stream via roleSent.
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
