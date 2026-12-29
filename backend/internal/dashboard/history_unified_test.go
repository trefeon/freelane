package dashboard

import (
	"freelane/backend/internal/config"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/store"
	"freelane/backend/internal/testutil"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// unifiedReqWithQuery builds a GET request carrying raw query params for the
// history data readers.
func unifiedReqWithQuery(t *testing.T, raw string) *http.Request {
	t.Helper()
	return httptest.NewRequest(http.MethodGet, "/admin/api/history?"+raw, nil)
}

// durations and never depend on wall timing.
func waitSpillDrained(t *testing.T, d *Dashboard) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for d.spillPending() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if d.spillPending() > 0 {
		t.Fatalf("spill backlog stuck at %d after 15s", d.spillPending())
	}
}

// I1: every history mutation is visible to the next read synchronously —
// before the background flush lands. Pages upserts surface in
// PendingPageState, log records in the logs reader.
func TestUnifiedStoreSyncVisible(t *testing.T) {
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "i1.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	d := New(func() *config.Config { return &config.Config{} }, slog.Default(), nil, WithHistory(st))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	now := store.Millis(time.Now())
	d.EnqueueRequest(store.RequestRecord{ReqID: "r-i1", TS: now, Endpoint: "/v1/chat/completions", Model: "m", Status: "ok"})
	d.EnqueuePageState("overview", `{"cards":["a"]}`)

	// Visible synchronously, with the flush still pending.
	if n := d.spillPending(); n < 2 {
		t.Fatalf("spill backlog = %d, want >= 2 staged items", n)
	}
	if data, ok := d.PendingPageState("overview"); !ok || data != `{"cards":["a"]}` {
		t.Fatalf("PendingPageState = %q,%v, want cards,true", data, ok)
	}
	// Overwrite wins synchronously too.
	d.EnqueuePageState("overview", `{"cards":["b"]}`)
	if data, ok := d.PendingPageState("overview"); !ok || data != `{"cards":["b"]}` {
		t.Fatalf("PendingPageState after overwrite = %q,%v, want b,true", data, ok)
	}

	// And the flush delivers every row to the DB exactly once.
	waitSpillDrained(t, d)
	reqs, err := st.QueryRequests(0, 0)
	if err != nil {
		t.Fatalf("QueryRequests: %v", err)
	}
	if len(reqs) != 1 || reqs[0].ReqID != "r-i1" {
		t.Fatalf("persisted request rows = %+v, want [r-i1]", reqs)
	}
	if data, ok, err := st.GetPageState("overview"); err != nil || !ok || data != `{"cards":["b"]}` {
		t.Fatalf("persisted page = %q,%v,%v, want b,true,nil", data, ok, err)
	}
}

// I2: no disk I/O on the mutation path. With write-call counting enabled,
// staging history writes performs zero store writes; the background flush
// performs at most one batched transaction per table.
func TestUnifiedStoreNoDiskOnMutationPath(t *testing.T) {
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "i2.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	d := New(func() *config.Config { return &config.Config{} }, slog.Default(), nil, WithHistory(st))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	store.SetHistoryWriteCounting(true)
	defer store.SetHistoryWriteCounting(false)
	now := store.Millis(time.Now())
	d.EnqueueRequest(store.RequestRecord{ReqID: "r-i2", TS: now, Endpoint: "/v1/chat/completions", Status: "ok"})
	d.EnqueuePageState("overview", `{"a":1}`)
	d.enqueueSpill(logring.Entry{Level: "INFO", Message: "hello"})
	if got := store.HistoryWriteCount(); got != 0 {
		t.Fatalf("store writes during staging = %d, want 0 (no disk on mutation path)", got)
	}
	waitSpillDrained(t, d)
	if got := store.HistoryWriteCount(); got == 0 || got > 3 {
		t.Fatalf("store writes after flush = %d, want 1..3 (one batch per table)", got)
	}
}

// I2 (batch discipline): 250 log records flush in at most 3 batched writes
// (100/100/50), never one write per row.
func TestUnifiedStoreSpillBatches(t *testing.T) {
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "i2batch.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	d := New(func() *config.Config { return &config.Config{} }, slog.Default(), nil, WithHistory(st))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	store.SetHistoryWriteCounting(true)
	defer store.SetHistoryWriteCounting(false)
	for range 250 {
		d.enqueueSpill(logring.Entry{Level: "INFO", Message: "batch line"})
	}
	waitSpillDrained(t, d)
	if got := store.HistoryWriteCount(); got == 0 || got > 3 {
		t.Fatalf("store writes for 250 rows = %d, want 1..3 batches", got)
	}
	rows, err := st.QueryLogs(store.LogFilter{Limit: 5000})
	if err != nil {
		t.Fatalf("QueryLogs: %v", err)
	}
	if len(rows) != 250 {
		t.Fatalf("persisted rows = %d, want 250", len(rows))
	}
	if got := d.spillStats(); got != 0 {
		t.Fatalf("dropped = %d, want 0", got)
	}
}

// I2 (drop accounting): overfilling the buffer drops with a counter and
// never shows dropped rows as pending.
func TestUnifiedStoreSpillDropsCounted(t *testing.T) {
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "i2drop.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	d := New(func() *config.Config { return &config.Config{} }, slog.Default(), nil, WithHistory(st))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	// Fill past the 1024 buffer without yielding to the consumer. Staging
	// 2000 items guarantees drops regardless of consumer progress.
	sent := 0
	for range 2000 {
		before := d.spillStats()
		d.enqueueSpill(logring.Entry{Level: "INFO", Message: "flood"})
		sent++
		if d.spillStats() > before && sent > spillBufSize {
			break
		}
	}
	if got := d.spillStats(); got == 0 {
		t.Skip("consumer kept up with 2000 staged rows; drop path not exercised")
	}
	if got := d.SpillDroppedByKind(spillKindLog); got != d.spillStats() {
		t.Fatalf("per-kind log drops = %d, total = %d, want equal", got, d.spillStats())
	}
}

// I4: the history plane never reads or writes the .env file. There is no
// dotenv import in the plane (pinned by TestUnifiedStoreNoDotenvImports),
// and staging plus the full flush leave a planted .env byte-identical.
func TestUnifiedStoreEnvUntouched(t *testing.T) {
	dir := testutil.TempDir(t)
	envPath := filepath.Join(dir, ".env")
	seed := []byte("ADMIN_TOKEN=seed\nLOG_LEVEL=debug\n")
	if err := os.WriteFile(envPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "i4.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	d := New(func() *config.Config { return &config.Config{} }, slog.Default(), nil, WithHistory(st))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	now := store.Millis(time.Now())
	d.EnqueueRequest(store.RequestRecord{ReqID: "r-i4", TS: now, Endpoint: "/v1/chat/completions", Status: "ok"})
	d.EnqueuePageState("overview", `{"a":1}`)
	d.enqueueSpill(logring.Entry{Level: "INFO", Message: "hello"})
	d.purgeHistory()
	waitSpillDrained(t, d)
	after, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read .env: %v", err)
	}
	if string(after) != string(seed) {
		t.Fatalf(".env changed: was %q, now %q", seed, after)
	}
}
