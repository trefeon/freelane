package dashboard_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"freelane/backend/internal/config"
	"freelane/backend/internal/dashboard"
	"freelane/backend/internal/store"
	"freelane/backend/internal/testutil"
)

func seedHistory(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "h.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.AppendLogs([]store.LogEntry{{TS: 1200, Level: "info", Msg: "chat done", ReqID: "r1"}}); err != nil {
		t.Fatalf("AppendLogs: %v", err)
	}
	return st
}

func historyMux(st *store.Store) *httptest.Server {
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, slog.Default(), nil, dashboard.WithHistory(st))
	mux := http.NewServeMux()
	mux.Handle("GET /admin/api/logs/history", d.APIHandler("logs/history"))
	return httptest.NewServer(mux)
}

func getHistoryJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec,noctx // hermetic httptest server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200", url, resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLogsHistoryEndpoint(t *testing.T) {
	ts := historyMux(seedHistory(t))
	t.Cleanup(ts.Close)

	got := getHistoryJSON(t, ts.URL+"/admin/api/logs/history?msg=chat")
	if got["enabled"] != true {
		t.Fatalf("enabled = %v, want true", got["enabled"])
	}
	entries, _ := got["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	e, _ := entries[0].(map[string]any)
	if e["msg"] != "chat done" || e["req_id"] != "r1" || e["level"] != "info" {
		t.Fatalf("entry = %v", e)
	}
}

// Live-only dashboards answer every history row with enabled=false.
func TestHistoryEndpointsLiveOnly(t *testing.T) {
	cfg := &config.Config{}
	d := dashboard.New(func() *config.Config { return cfg }, slog.Default(), nil)
	mux := http.NewServeMux()
	mux.Handle("GET /admin/api/logs/history", d.APIHandler("logs/history"))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	if got := getHistoryJSON(t, ts.URL+"/admin/api/logs/history"); got["enabled"] != false {
		t.Errorf("logs/history enabled = %v, want false", got["enabled"])
	}
}
