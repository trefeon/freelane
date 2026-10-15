package server

import (
	"context"
	"io"
	"net/http"
	"time"

	"freelane/backend/internal/convert"
	"freelane/backend/internal/phasetiming"
)

// --- Shared completion engine (protocol-neutral) ---
//
// The normalize→lane→relay core every completion surface runs on (chatCore)
// plus the plain SSE plumbing every relay shares (relayReadLoop, lineChunk,
// keepaliveInterval — engine_sse.go). Protocol policy does NOT live here —
// each surface's handler, wire translation, stream relay and error envelope
// live in its own file:
//
//	openai.go            /v1/chat/completions handler (+ openai_stream.go relays)
//	responses.go         /v1/responses handler (+ responses_stream.go relays)
//	anthropic.go         /v1/messages handler (+ anthropic_stream.go,
//	                     anthropic_json.go, anthropic_count.go, anthropic_errors.go,
//	                     streamxml_anthropic.go)
//	models.go            /v1/models catalog
//	lane.go              the keyless lane transport dispatch
//
// The pooled Freebuff side was excised with the Freebuff-removal
// workstream (docs/decisions/freebuff-removal.md): a turn is served by the
// lane its model id names, or it is refused — there is no lease, no session
// and no run anymore.
//
// Kindly keep it that way: a protocol-specific branch added here is a
// debugging regression — the entire point of the split is that an Anthropic
// bug never requires reading OpenAI relay code and vice versa.

// relayFunc relays the lane's SSE reader to the client in the endpoint's
// wire format (chat.completion chunks, Responses events, or Anthropic
// events). Implementations set their own headers, flush, and write terminal
// frames. chatStart is when the lane chat call returned; the first relayed
// chunk records the upstream TTFB phase.
type relayFunc func(ctx context.Context, w http.ResponseWriter, up io.Reader, stats *relayStats, chatStart time.Time)

// chatCore is the shared lane→relay core for every completion-style
// endpoint (chat completions, Responses, Anthropic messages): resolve the
// lane the client's model id named, run ONE lane attempt, then relay the
// forced stream to the client through relay. kind names the endpoint in
// request/done log lines.
//
// A model no lane owns is refused here with the 404 model_not_found copy:
// the pooled Freebuff transport that used to serve it is gone
// (docs/decisions/freebuff-removal.md), and pretending otherwise would be
// the one thing this surface must never do. The handlers gate earlier (a
// genuinely unknown id never reaches this core); this branch covers the
// race where a reload removed a lane between the handler's gate and this
// dispatch.
func (s *Server) chatCore(w http.ResponseWriter, r *http.Request, model string, stream bool, normalized []byte, toolMap convert.ToolMapper, reasoningEffort, kind string, relay relayFunc) {
	// Issue #140: the tool-name tolerance map. toolMap is the SAME mapper the
	// handler normalized with (NormalizeRequestMapped) — never a rebuild from
	// the client body, because the request leg's name-uniqueness dedupe only
	// exists on that instance: a later client tool whose resolved wire name is
	// already taken virtualizes to mcp__<client name> inside ToUpstream
	// (issue #685: opencode v2 offers bash + execute — CodeMode's model-facing
	// tool, packages/codemode/docs/codemode.md — both mapping to
	// run_terminal_command, so the model called the virtualized mcp__execute
	// and a rebuilt mapper leaked that name to a client that never offered it).
	// D1: the access wrapper minted the request's correlation id; direct
	// handler calls (tests) mint here so it is never empty. The value is
	// threaded into the request context AND into the lane request so the
	// transport's log lines share it.
	reqID := reqIDFrom(r.Context())
	if reqID == "" {
		reqID = newReqID()
	}
	st := &chatTraceState{reqID: reqID, clientRequestID: clientRequestID(r)}
	// Wire shape for the trace line (gate debuggability): the mapper
	// already scanned the client body, so the counts ride free.
	st.toolCount, st.floorOnly = toolMap.ToolCount(), toolMap.FloorOnly()
	ctx, phases := phasetiming.WithContext(context.WithValue(r.Context(), reqIDKey{}, reqID))
	start := time.Now()

	reqAttrs := []any{
		"req_id", reqID,
		"model", model,
		"stream", stream,
		"remote", remoteHost(r),
		"msgs", toolMap.MsgCount(),
		"tools", toolMap.ToolCount(),
	}
	if reasoningEffort != "" {
		reqAttrs = append(reqAttrs, "reasoning_effort", reasoningEffort)
	}
	s.logger.Info(kind+" request", reqAttrs...)
	// Client-side per-IP rate limiting runs in the OUTERMOST request wrapper
	// (Handler): it must cover every /v1/* surface with a single bucket, so
	// this core deliberately does not re-limit — direct handler calls (unit
	// tests) skip the limiter on purpose.
	// One request, one snapshot: requireAuth pinned the config it made its
	// pass-through decision with into the request context; chatCore and
	// authorized route from that same view, so a config swap mid-request
	// cannot split the decision across two configs.
	cfg := cfgSnapshotFrom(r.Context())
	if cfg == nil {
		// No stamped snapshot (direct handler calls in tests): load live.
		cfg = s.cfg.Load()
	}
	if len(cfg.APIKeys) > 0 && !s.authorized(cfg, r) {
		s.writeClientError(w, r, http.StatusUnauthorized,
			"Invalid API key", "invalid_api_key", 0)
		return
	}
	// Key identity for usage tracking: requests attribute the caller's
	// API-key hash. Re-stamp the derived context so recordUsage below reads
	// the routing decision, not requireAuth's pre-routing best effort; the
	// trace state carries the same value to the request-record persist path.
	clientKeyHash := ""
	if ok, hash := s.authorizedWithIdentity(cfg, r); ok {
		clientKeyHash = hash
	}
	ctx = withClientKeyHash(ctx, clientKeyHash)
	st.clientKeyHash = clientKeyHash

	// Keyless lane dispatch (ADR docs/decisions/keyless-lanes.md): the
	// branch sits after the client credential gate — a lane saves the client
	// nothing if API_KEYS still refuses it.
	lane, laneModel, isLane := s.lanes.LaneOf(model)
	if !isLane {
		// No lane owns this model and the pooled transport is gone: refuse
		// with the same 404 the handlers use for a genuinely unknown id.
		phases.Since(phasetiming.TotalMS, start)
		s.traceChat(model, time.Since(start).Milliseconds(), "error", "model_not_found", phases.All(), st)
		s.writeClientError(w, r, http.StatusNotFound,
			"The model '"+model+"' does not exist", "model_not_found", 0)
		return
	}
	s.laneChat(ctx, w, r, lane, laneModel, model, normalized, toolMap, kind, relay, st)
}
