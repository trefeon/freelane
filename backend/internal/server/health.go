package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// handleHealthz reports uptime and the served keyless lane catalog. The
// pooled fields (per-token snapshot, session locality, routing mode) died
// with the pooled transport (docs/decisions/freebuff-removal.md).
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":         "ok",
		"uptime_seconds": time.Since(s.started).Seconds(),
		"models":         s.servedModelCount(),
		"lanes":          s.lanes.Len(),
	})
}

// escapeLabelValue escapes a Prometheus label value per the text exposition
// format: backslash, double quote, and newline are escaped; everything else
// passes through unchanged.
func escapeLabelValue(v string) string {
	if !strings.ContainsAny(v, `\"\n`) {
		return v
	}
	var sb strings.Builder
	for _, r := range v {
		switch r {
		case '\\':
			sb.WriteString(`\\`)
		case '"':
			sb.WriteString(`\"`)
		case '\n':
			sb.WriteString(`\n`)
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// handleMetrics exports Prometheus metrics (#24): process uptime, the served
// lane catalog size, local rate-limit rejections, and the dashboard log-ring
// counters. The pooled series (per-token messages/requests/quota/session
// gauges) died with the pooled transport.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var sb strings.Builder
	uptime := time.Since(s.started).Seconds()

	sb.WriteString("# HELP freelane_proxy_uptime_seconds Process uptime in seconds\n")
	sb.WriteString("# TYPE freelane_proxy_uptime_seconds gauge\n")
	fmt.Fprintf(&sb, "freelane_proxy_uptime_seconds %.2f\n\n", uptime)

	sb.WriteString("# HELP freelane_proxy_models_total Count of models available on the keyless lanes\n")
	sb.WriteString("# TYPE freelane_proxy_models_total gauge\n")
	fmt.Fprintf(&sb, "freelane_proxy_models_total %d\n\n", s.servedModelCount())

	sb.WriteString("# HELP freelane_proxy_lanes_total Count of registered keyless lanes\n")
	sb.WriteString("# TYPE freelane_proxy_lanes_total gauge\n")
	fmt.Fprintf(&sb, "freelane_proxy_lanes_total %d\n\n", s.lanes.Len())

	sb.WriteString("# HELP freelane_proxy_rate_limit_rejected_total Total client requests rejected by local rate limiter\n")
	sb.WriteString("# TYPE freelane_proxy_rate_limit_rejected_total counter\n")
	fmt.Fprintf(&sb, "freelane_proxy_rate_limit_rejected_total %d\n\n", s.rateLimitRejections.Load())

	if s.logs != nil {
		// T20: handled-record counters from the dashboard log ring. The key
		// is logring's "level|msg" (level lowercased). msg is a free-form
		// operator message, so the label is escaped like every upstream-
		// derived label.
		sb.WriteString("# HELP freelane_proxy_log_events_total Log records handled per level and message\n")
		sb.WriteString("# TYPE freelane_proxy_log_events_total counter\n")
		for key, n := range s.logs.Counts() {
			level, msg, ok := strings.Cut(key, "|")
			if !ok {
				continue
			}
			fmt.Fprintf(&sb, "freelane_proxy_log_events_total{level=\"%s\",msg=\"%s\"} %d\n",
				escapeLabelValue(level), escapeLabelValue(msg), n)
		}
		sb.WriteString("\n")
	}

	_, _ = w.Write([]byte(sb.String()))
}
