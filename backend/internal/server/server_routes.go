package server

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// handleRoot answers GET /: 302 to /admin when the dashboard is enabled, 404
// otherwise. The exact-root pattern leaves every other path on the ServeMux
// default (/v1/*, /healthz, /metrics, /admin/* contracts untouched).
func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Load().DashboardEnabled {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusFound)
}

// Handler returns the route table wrapped in an access-log middleware. Method
// mismatches and unknown paths get the ServeMux's automatic 405/404.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerOpenAIRoutes(mux)
	s.registerAnthropicRoutes(mux)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /{$}", s.handleRoot)
	if s.cfg.Load().DashboardEnabled {
		s.admin.RegisterAdminRoutes(mux, s.dash, s.cfg.Load, s.requireAdminToken)
	}
	// CORS middleware wraps the whole route table: it answers OPTIONS
	// preflights on the /v1/* API surface with 204 and stamps the allow
	// headers on every /v1/* response. Admin routes are intentionally left
	// untouched (cookie-authenticated dashboard; SameSite=Strict already
	// blocks cross-site reads, and an allow-origin would add nothing there).
	cors := s.corsMiddleware(mux)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// D1: mint the request's correlation id exactly once here, then
		// carry it in the request context so every downstream log line
		// (chat routing/done/trace, request failed, upstream do/retry)
		// shares it. Handlers reached without this wrapper (direct calls
		// in tests) mint a fallback id in chatCore.
		reqID := newReqID()
		ctx, accessTok := withAccessToken(r.Context())
		r = r.WithContext(context.WithValue(ctx, reqIDKey{}, reqID))
		// Echo the minted id so callers can join client-side traces with
		// gateway logs. Set before any downstream write (headers flush on
		// the first WriteHeader) so EVERY path through this wrapper
		// carries it — logged and silent (healthz/probes, dashboard GET
		// polls) alike, plus the early rate-limit refusal below. The
		// inbound X-Request-Id is never adopted (spoofable); it is only
		// logged as client_request_id.
		w.Header().Set("X-Request-Id", reqID)
		// Client-side per-IP rate limiting at the OUTERMOST wrapper (issue
		// #137): when RATE_LIMIT_PER_IP is enabled every /v1/* route is
		// covered — chat completions, Responses, Anthropic messages,
		// count_tokens, /v1/models — not just the completion core, so a
		// client cannot burn upstream work through an unthrottled surface.
		// Exempt (documented): /admin/* (the dashboard owns its own
		// throttles), /healthz and /metrics (liveness/monitoring must never
		// be rate-limited away), CORS OPTIONS preflights (they must answer
		// so browsers learn the policy), and non-/v1/ paths (404s are
		// logged only, they cost no upstream work).
		cfg := s.cfg.Load()
		if cfg.RateLimitPerIP > 0 && strings.HasPrefix(r.URL.Path, "/v1/") && r.Method != http.MethodOptions {
			if allowed, retryAfter := s.rateLimiter.Allow(r.RemoteAddr); !allowed {
				retrySec := int(math.Ceil(retryAfter.Seconds()))
				if retrySec < 1 {
					retrySec = 1
				}
				s.logger.Warn("rate limit exceeded",
					"remote", remoteHost(r),
					"req_id", reqID,
					"retry_after_sec", retrySec,
				)
				s.rateLimitRejections.Add(1)
				// One envelope dispatch (issue #253): the wire decides the
				// body shape; the Retry-After ceiling is computed inside.
				s.writeClientError(w, r, http.StatusTooManyRequests,
					fmt.Sprintf("client rate limit exceeded (Retry-After: %ds)", retrySec),
					"rate_limit_exceeded", retryAfter)
				return
			}
		}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		cors.ServeHTTP(sw, r)
		attrs := []any{
			"req_id", reqID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"ms", time.Since(start).Milliseconds(),
			"remote", remoteHost(r),
		}
		// The client's X-Request-Id is preserved as a separate
		// client_request_id field (never trusted as the correlation key).
		if crid := clientRequestID(r); crid != "" {
			attrs = append(attrs, "client_request_id", crid)
		}
		// Token identity for abusive-key triage from access lines alone:
		// chatCore stashed the serving lease's label (1-based index,
		// never the raw key) into the carrier during the
		// request; non-chat surfaces and pre-lease refusals leave it
		// empty and the field stays absent (ring-only there).
		if accessTok.token != "" {
			attrs = append(attrs, "token", accessTok.token)
		}
		// T17: LOG_ACCESS=false disables access lines entirely. Silent
		// paths (probes + dashboard GET polls) never log; quiet endpoints
		// (OPTIONS preflights) and UNKNOWN paths (404s) are rate-limited
		// to one access line per path per accessQuietWindow, and the
		// quiet-class budget caps the total quiet lines per window — a
		// client minting distinct paths cannot grow the access log without
		// bound (per-path gating alone would pass one line per unique
		// path). req_id/client_request_id survive in both cases.
		if !cfg.LogAccess {
			return
		}
		if silentAccessPath(r.Method, r.URL.Path) {
			return
		}
		if quiet := quietAccessPath(r.Method, r.URL.Path) || sw.status == http.StatusNotFound; quiet {
			if !s.gates.accessLogDue(r.URL.Path, start) || !s.gates.accessQuietBudgetDue(start) {
				return
			}
		}
		s.logger.Info("access", attrs...)
	})
	// gzip wraps the ENTIRE route table (admin + APIs). Streaming
	// responses are exempted inside by Content-Type gate; HEAD and
	// no-body statuses are skipped.
	return gzipMiddleware(h)
}
