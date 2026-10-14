package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"freebuff-proxy/backend/internal/convert"
	"freebuff-proxy/backend/internal/lanes"
	"freebuff-proxy/backend/internal/lanewire"
)

// Keyless lanes (ADR docs/decisions/keyless-lanes.md).
//
// A lane is a sibling TRANSPORT, not a mode: no pool token, no session, no
// run, no credit meter. A turn either goes to the lane the client's model id
// names, or it goes to the pool exactly as it did before lanes existed. The
// shipped lane table is EMPTY, so nothing here fires in production until an
// iteration registers its first lane — and then the change stays confined to
// this file plus the registry that feeds it.

// laneModelRows renders the /v1/models rows for every registered lane model.
//
// A lane row deliberately carries no tier, offer or access-tier field: those
// describe a pool entitlement and a lane has none. It carries what is true of
// it — the measured spec-lock numbers and the wire shapes a live probe
// confirmed — so a picker can render an honest row instead of guessing from
// the id.
//
// MODELS_ALLOW still applies: an operator allowlist that exempted a whole
// transport would be a silent bypass.
func (s *Server) laneModelRows(created int64) []map[string]any {
	entries := s.lanes.Models()
	if len(entries) == 0 {
		return nil
	}
	allow := s.cfg.Load().ModelsAllow
	rows := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if !allowedByList(e.ID, allow) && (e.Alias == "" || !allowedByList(e.Alias, allow)) {
			continue
		}
		rows = append(rows, map[string]any{
			"id":                 e.ID,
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
		})
	}
	return rows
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
// What it deliberately does NOT do is touch pool state. There is no lease to
// release, no run to FINISH and no spend to record — those belong to the
// account-bound path, and inventing lane equivalents would make an operator's
// credit meter lie.
func (s *Server) laneChat(ctx context.Context, w http.ResponseWriter, r *http.Request, lane lanes.Lane, model lanes.ModelDef, requested string, normalized []byte, toolMap convert.ToolMapper, kind string, relay relayFunc) {
	start := time.Now()
	client, err := s.laneClient(lane)
	if err != nil {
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
		s.writeLaneError(w, r, err, lane, model)
		return
	}
	defer func() { _ = up.Close() }()
	w.Header().Set("X-FreeBuff-Served-Model", model.ID)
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
	stats := &relayStats{servedModel: model.ID, toolMap: toolMap}
	relay(ctx, w, up, stats, chatStart)
	s.recordUsage(ctx, stats, model.ID)
	s.logger.Info(kind+" lane done",
		"req_id", reqIDFrom(r.Context()),
		"lane", lane.ID,
		"model", model.ID,
		"ms", time.Since(start).Milliseconds(),
		"chunks", stats.chunks,
		"bytes", stats.bytes,
		"aborted", stats.aborted,
	)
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
