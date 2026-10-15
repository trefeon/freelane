package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"freelane/backend/internal/convert"
	"freelane/backend/internal/lanes"
	"freelane/backend/internal/lanewire"
	"freelane/backend/internal/phasetiming"
)

// Keyless lanes (ADR docs/decisions/keyless-lanes.md).
//
// A lane is a TRANSPORT, not a mode: no pool token, no session, no run, no
// credit meter. The pooled Freebuff side was excised with the
// Freebuff-removal workstream (docs/decisions/freebuff-removal.md): a turn
// is served by the lane the client's model id names, or it is refused. The
// shipped lane table is installed by the boot path (lanes.Builtins).

// laneModelRows renders the /v1/models rows for every registered lane model,
// MODELS_ALLOW already applied (laneEntries).
func (s *Server) laneModelRows(created int64) []map[string]any {
	entries := s.laneEntries()
	if len(entries) == 0 {
		return nil
	}
	rows := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, laneModelRow(e, e.ID, created))
	}
	return rows
}

// laneModelRow renders one lane model as a /v1/models row. id is the id the
// caller asked for (the list echoes the canonical id; retrieve echoes its
// path). A lane row deliberately carries no tier, offer or access-tier
// field: those describe a pool entitlement and a lane has none. It carries
// what is true of it — the measured spec-lock numbers and the wire shapes a
// live probe confirmed — so a picker can render an honest row instead of
// guessing from the id.
func laneModelRow(e lanes.Entry, id string, created int64) map[string]any {
	row := map[string]any{
		"id":                 id,
		"object":             "model",
		"created":            created,
		"owned_by":           e.Lane.ID,
		"available":          true,
		"status":             "lane",
		"lane":               e.Lane.ID,
		"context_length":     e.Model.ContextTokens,
		"max_output_tokens":  e.Model.MaxOutputTokens,
		"supports_streaming": e.Model.Streaming,
		"supports_tools":     e.Model.Tools,
		"supports_reasoning": e.Model.Reasoning,
		"supports_vision":    e.Model.Vision,
		"reasoning_efforts":  e.Model.Efforts,
		"wire_shapes":        e.Model.Shapes,
		"direct_only":        e.Lane.DirectOnly,
	}
	if e.Alias != "" {
		row["alias"] = e.Alias
	}
	return row
}

// laneClient returns the cached transport for a lane, building it on first
// use. A lane's endpoint is fixed for the process lifetime, so its client is
// built once and shared.
func (s *Server) laneClient(lane lanes.Lane) (*lanewire.Client, error) {
	s.laneClientsMu.Lock()
	defer s.laneClientsMu.Unlock()
	if c, ok := s.laneClients[lane.ID]; ok {
		return c, nil
	}
	c, err := lanewire.New(lane, lanewire.Options{UserAgent: "freelane-proxy/" + s.versionLabel()})
	if err != nil {
		return nil, err
	}
	if s.laneClients == nil {
		s.laneClients = map[string]*lanewire.Client{}
	}
	s.laneClients[lane.ID] = c
	return c, nil
}

// versionLabel is the release tag for the lane User-Agent ("dev" on a dev
// build), matching what the pooled clients advertise.
func (s *Server) versionLabel() string {
	if s.version == "" {
		return "dev"
	}
	return s.version
}

// laneChat relays one keyless turn through the lane the client's model id
// named.
//
// It borrows the surface's own relay function rather than re-implementing
// stream rewriting: the lane's upstream is OpenAI-shaped, so the gateway's
// convert IR is reused end to end. A lane that needed its own converter would
// be a lane that is translating, not forwarding.
//
// What it deliberately does NOT do is fake a pool accounting: there is no
// lease to release, no run to FINISH and no spend to record — the pooled
// transport that owned those died with the vendor
// (docs/decisions/freebuff-removal.md). It does finish the request's own
// observability: the chat trace line and the dashboard usage record, exactly
// as the pooled path left them.
func (s *Server) laneChat(ctx context.Context, w http.ResponseWriter, r *http.Request, lane lanes.Lane, model lanes.ModelDef, requested string, normalized []byte, toolMap convert.ToolMapper, kind string, relay relayFunc, st *chatTraceState) {
	start := time.Now()
	phases := phasetiming.FromContext(ctx)
	client, err := s.laneClient(lane)
	if err != nil {
		phases.Since(phasetiming.TotalMS, start)
		s.traceChat(model.ID, time.Since(start).Milliseconds(), "error", "lane_unavailable", phases.All(), st)
		s.logger.Error(kind+" lane transport unavailable", "lane", lane.ID, "model", model.ID, "err", err)
		s.writeClientError(w, r, http.StatusBadGateway, "keyless lane unavailable", "lane_unavailable", 0)
		return
	}
	// Stream upstream unconditionally, exactly as the pooled path does: the
	// surface relay consumes an SSE body either way and buffers it when the
	// client asked for a single JSON answer. A lane that honored the client's
	// stream:false would answer with a JSON document the relay cannot drain.
	body := forceStreaming(normalized)
	up, err := client.ChatCompletions(ctx, lanewire.Request{Model: model.ID, Body: body, Stream: true})
	if err != nil {
		refusalClass := "lane_error"
		var refusal *lanewire.Error
		if errors.As(err, &refusal) {
			refusalClass = refusal.Kind.Error()
		}
		phases.Since(phasetiming.TotalMS, start)
		s.traceChat(model.ID, time.Since(start).Milliseconds(), "error", refusalClass, phases.All(), st)
		s.writeLaneError(w, r, err, lane, model)
		return
	}
	defer func() { _ = up.Close() }()
	w.Header().Set("X-Freelane-Served-Model", model.ID)
	s.logger.Info(kind+" lane routing",
		"req_id", reqIDFrom(r.Context()),
		"lane", lane.ID,
		"model", model.ID,
		"requested", requested,
		"remote", remoteHost(r),
		"msgs", toolMap.MsgCount(),
		"tools", toolMap.ToolCount(),
	)
	chatStart := time.Now()
	stats := &relayStats{servedModel: model.ID, requestedModel: requested, toolMap: toolMap}
	relay(ctx, w, up, stats, chatStart)
	// Usage log: persist the completion's token split into the dashboard ring
	// from the stats the relay filled.
	s.recordUsage(ctx, stats, model.ID)
	// Traces enrichment: carry the split onto the "chat trace" line below
	// (traceChat omits the keys when no usage block was observed).
	if st != nil {
		st.usageInput, st.usageOutput, st.usageCached, st.usageReasoning, st.usageTotal = stats.usageInput, stats.usageOutput, stats.usageCached, stats.usageReasoning, stats.usageTokens
	}
	phases.Since(phasetiming.TotalMS, start)
	ms := time.Since(start).Milliseconds()
	s.logger.Info(kind+" lane done",
		"req_id", reqIDFrom(r.Context()),
		"lane", lane.ID,
		"model", model.ID,
		"ms", ms,
		"chunks", stats.chunks,
		"bytes", stats.bytes,
		"aborted", stats.aborted,
	)
	s.traceChat(model.ID, ms, "ok", "", phases.All(), st)
}

// forceStreaming rewrites the normalized body to stream, mirroring the
// pooled path's forced-streaming envelope (upstream/chat.go injectEnvelope).
// The client's own stream flag is intentionally NOT forwarded: the surface
// relay owns the client's answer shape, not the upstream's.
func forceStreaming(normalized []byte) []byte {
	var payload map[string]any
	if err := json.Unmarshal(normalized, &payload); err != nil {
		// Not a JSON object: forward it untouched and let the lane answer.
		// Guessing here would fabricate a request the client never made.
		return normalized
	}
	if payload["stream"] == true {
		return normalized
	}
	payload["stream"] = true
	out, err := json.Marshal(payload)
	if err != nil {
		return normalized
	}
	return out
}

// writeLaneError maps one classified lane refusal onto the client's wire.
//
// The mapping is the honest one: a throttled lane is a 429 carrying its own
// backoff hint, a credential demand is a 502 (the GATEWAY lost its keyless
// property, not the client's request), and everything else — every 5xx, every
// transport failure, every error frame inside a 200 stream — is a 502 saying
// the lane failed. None of them says "this model does not exist", because
// none of them is evidence of that.
func (s *Server) writeLaneError(w http.ResponseWriter, r *http.Request, err error, lane lanes.Lane, model lanes.ModelDef) {
	var refusal *lanewire.Error
	if !errors.As(err, &refusal) {
		// Not a refusal: the transport could not be built or the body was
		// unusable, so there is no upstream verdict to report.
		s.logger.Error("lane request failed before any verdict", "lane", lane.ID, "model", model.ID, "err", err)
		s.writeClientError(w, r, http.StatusBadGateway, "keyless lane unavailable", "lane_unavailable", 0)
		return
	}
	s.logger.Warn("lane refusal",
		"lane", lane.ID,
		"model", model.ID,
		"code", refusal.Code,
		"status", refusal.Status,
		"in_stream", refusal.InStream,
		"kind", refusal.Kind.Error(),
	)
	switch refusal.Kind {
	case lanewire.ErrRateLimited:
		s.writeClientError(w, r, http.StatusTooManyRequests,
			"keyless lane "+lane.ID+" is rate limited: "+refusal.Body, "rate_limit_exceeded", refusal.RetryAfter)
	case lanewire.ErrModelUnavailable:
		s.writeClientError(w, r, http.StatusBadRequest,
			"The model '"+model.ID+"' is not available on lane "+lane.ID, "model_unavailable", 0)
	case lanewire.ErrRegionBlocked:
		s.writeClientError(w, r, http.StatusForbidden,
			"keyless lane "+lane.ID+" does not serve this region", "region_blocked", 0)
	case lanewire.ErrContentRefused:
		s.writeClientError(w, r, http.StatusBadRequest,
			"keyless lane "+lane.ID+" refused this request", "content_filtered", 0)
	case lanewire.ErrCredentialRequired:
		// The lane stopped being keyless. That is a gateway-side fact the
		// operator must see and the client cannot fix — never a 401, which
		// would send it hunting for its own credentials.
		s.writeClientError(w, r, http.StatusBadGateway,
			"keyless lane "+lane.ID+" now requires a credential", "lane_credential_required", 0)
	default:
		s.writeClientError(w, r, http.StatusBadGateway,
			"keyless lane "+lane.ID+" failed: "+refusal.Body, "lane_error", refusal.RetryAfter)
	}
}
