package server

import (
	"encoding/json"
	"time"

	"freelane/backend/internal/phasetiming"
	"freelane/backend/internal/store"
)

// stampOpenAISystemCacheMarker stamps {"type":"ephemeral"} cache_control on
// the system message of an OpenAI-family chat body, matching the official
// CLI's own POST (live-captured 2026-09-28, CLI 0.1.2: system object carries
// the marker, string content, all models). OpenAI-family ingress ONLY
// (chat + responses): the Anthropic ingress drops client markers by
// construction and its conformance tests pin a marker-free upstream body,
// and that surface has no CLI equivalent to match. Unmarshal failure
// returns the body untouched (callers already validated it).
func stampOpenAISystemCacheMarker(body []byte) []byte {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return body
	}
	msgs, ok := payload["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return body
	}
	sys, ok := msgs[0].(map[string]any)
	if !ok || sys["role"] != "system" {
		return body
	}
	sys["cache_control"] = map[string]any{"type": "ephemeral"}
	out, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return out
}

// systemCacheMarker reports whether the chat body's system message already
// carries a cache_control marker (proxy-stamped on the OpenAI-family
// ingress). Used to preserve the marker across fallback re-normalizes
// whose client-marker strip cannot distinguish origin.
func systemCacheMarker(body []byte) bool {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return false
	}
	msgs, ok := payload["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return false
	}
	sys, ok := msgs[0].(map[string]any)
	if !ok || sys["role"] != "system" {
		return false
	}
	_, ok = sys["cache_control"].(map[string]any)
	return ok
}

// traceChat records a structured "chat trace" entry for the dashboard
// traces page (the page filters the shared log ring by msg == "chat trace").
// phases carries the per-request latency phases (#89); the map is ordered
// deterministically for stable log output. st carries the request's wire
// shape and usage split (nil-safe: a refusal before any normalization
// passes a zero state).
func (s *Server) traceChat(model string, ms int64, status, errClass string, phases map[string]int64, st *chatTraceState) {
	attrs := []any{"model", model, "status", status, "ms", ms}
	if st != nil {
		if st.reqID != "" {
			attrs = append(attrs, "req_id", st.reqID)
		}
		if st.clientRequestID != "" {
			attrs = append(attrs, "client_request_id", st.clientRequestID)
		}
	}
	if errClass != "" {
		attrs = append(attrs, "error", errClass)
	}
	// Token split for the traces enrichment: integer attrs under the exact
	// UsageRecord key names, logged only when the relay observed a real
	// usage block. An ok-status chat with no usage block logs usage=absent
	// instead, so a 0-token row reads as "upstream sent nothing" rather
	// than missing data. Wire shape for gate debuggability: tools is the
	// client-declared count, floor_only marks the OMP-family floor-only
	// replacement.
	if st != nil && st.usageTotal > 0 {
		attrs = append(attrs,
			"input", st.usageInput,
			"output", st.usageOutput,
			"cached", st.usageCached,
			"reasoning", st.usageReasoning,
			"total", st.usageTotal,
		)
	} else if st != nil && status == "ok" {
		attrs = append(attrs, "usage", "absent")
	}
	if st != nil {
		attrs = append(attrs, "tools", st.toolCount)
		if st.floorOnly {
			attrs = append(attrs, "floor_only", true)
		}
	}
	for _, name := range []string{
		phasetiming.UpstreamTTFBMS,
		phasetiming.TotalMS,
	} {
		if v, ok := phases[name]; ok {
			attrs = append(attrs, name, v)
		}
	}
	s.logger.Info("chat trace", attrs...)
	s.recordRequestOutcome(model, status, errClass, phases, st)
}

// recordRequestOutcome stages one /v1 inference outcome for the Logs console
// view. It runs on the chat path: the row rides the dashboard spill (no disk
// on the request path) and never fails the request. A nil store skips the
// write (live-only), a missing req_id skips it (the PRIMARY KEY cannot
// distinguish pre-attempt refusals — the ring log still carries them). When
// the dashboard is disabled but a history store exists, it falls back to a
// synchronous insert (warn-only on error).
func (s *Server) recordRequestOutcome(model, status, errClass string, phases map[string]int64, st *chatTraceState) {
	if s.hist == nil || st == nil || st.reqID == "" {
		return
	}
	var ttfb int64
	if phases != nil {
		ttfb = phases[phasetiming.UpstreamTTFBMS]
	}
	// clientKeyHash is the API-key identity (hex(sha256)[:16]); "" when no
	// key matched. The raw key never reaches the store.
	rec := store.RequestRecord{
		ReqID:         st.reqID,
		TS:            store.Millis(time.Now()),
		Endpoint:      "/v1/chat/completions",
		Model:         model,
		TokenIdx:      -1,
		Status:        status,
		TTFBms:        ttfb,
		Err:           errClass,
		ClientKeyHash: st.clientKeyHash,
	}
	if s.dash != nil {
		s.dash.EnqueueRequest(rec)
		return
	}
	if err := s.hist.RecordRequest(rec); err != nil {
		s.logger.Warn("request record failed", "err", err, "req_id", st.reqID)
	}
}

// chatTraceState accumulates the per-request wire-shape and usage data for
// the chat trace line. Created in chatCore (which owns the req_id); the
// usage split is filled by the surface relay after it drained the lane's
// stream, and laneChat finishes the trace.
type chatTraceState struct {
	reqID           string
	clientRequestID string
	// usageInput/usageOutput/usageCached/usageReasoning/usageTotal carry
	// the completed chat's token split onto the "chat trace" line for the
	// traces enrichment (dashboard parses the keys verbatim). Zero value
	// = no usage observed: the line omits the keys entirely.
	usageInput     int64
	usageOutput    int64
	usageCached    int64
	usageReasoning int64
	usageTotal     int64
	// toolCount is the client-declared tools length (toolMap.ToolCount)
	// and floorOnly whether the OMP-family floor-only wire replaced the
	// client defs (convert floorOnlyOMP). Logged as tools=N / floor_only
	// for wire-shape debuggability (gate verdicts key on definitions).
	toolCount int
	floorOnly bool
	// clientKeyHash is the client API-key identity for this request
	// (hex(sha256(rawKey))[:16]), "" when no key matched. Finalized by
	// chatCore; the usage ring (via the request context) and the
	// request_records row (via recordRequestOutcome) both read this same
	// value.
	clientKeyHash string
}
