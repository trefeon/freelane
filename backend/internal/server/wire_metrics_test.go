package server_test

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"freelane/backend/internal/logring"
	"freelane/backend/internal/testutil"
)

// TestMetricsRateLimitEvents and TestMetricsRateLimitEventsLabelEscaping are
// retired with the pooled rate-limit-event ledger: the
// freelane_proxy_rate_limit_events_total series was fed by per-token pool
// snapshots, which died with the pooled transport
// (docs/decisions/freebuff-removal.md). The surviving /metrics families are
// pinned by TestMetricsFamiliesContract, and label escaping by
// TestMetricsLogEvents below.

// TestMetricsLogEvents pins T20's metrics surface: handled log records
// render freelane_proxy_log_events_total keyed by level|msg (level
// lowercased), aggregated across the ring.
func TestMetricsLogEvents(t *testing.T) {
	ring := logring.NewHandler(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}), 200)
	logger := slog.New(ring)
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServerWithLogger(t, nil, logger, ring, mock)

	logger.Warn("pool exhausted", "token", "1")
	logger.Warn("pool exhausted")
	logger.Info("request handled")

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/metrics", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200: %s", resp.StatusCode, data)
	}
	body := string(data)
	for _, want := range []string{
		"# HELP freelane_proxy_log_events_total",
		"# TYPE freelane_proxy_log_events_total counter",
		`freelane_proxy_log_events_total{level="warn",msg="pool exhausted"} 2`,
		`freelane_proxy_log_events_total{level="info",msg="request handled"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %s in:\n%s", want, body)
		}
	}
}

// TestMetricsLogEventsLabelEscaping mirrors TestMetricsLabelEscaping for the
// msg label: quotes in operator log messages are escaped so the Prometheus
// text format stays parseable.
func TestMetricsLogEventsLabelEscaping(t *testing.T) {
	ring := logring.NewHandler(slog.NewTextHandler(io.Discard, nil), 100)
	logger := slog.New(ring)
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServerWithLogger(t, nil, logger, ring, mock)

	logger.Error(`upstream said "no"`)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/metrics", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200: %s", resp.StatusCode, data)
	}
	want := `freelane_proxy_log_events_total{level="error",msg="upstream said \"no\""} 1`
	if !strings.Contains(string(data), want) {
		t.Errorf("metrics missing escaped label %s in:\n%s", want, data)
	}
}
