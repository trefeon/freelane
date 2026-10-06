package dashboard_test

// tokens_multiaccount_test.go — N=3 roster proof for the dashboard tokens
// read path: three pooled accounts render as three independent token cards
// (never collapsed to one row), each carrying live per-lane telemetry, so a
// saturated lane reads saturated while idle lanes read idle.

import (
	"context"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/dashboard"
	"freebuff-proxy/backend/internal/pool"
	"freebuff-proxy/backend/internal/registry"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// multiTokenServer mounts the tokens JSON handlers over three pooled
// accounts (cap 1 per lane) and returns the pool so a test can hold turns.
func multiTokenServer(t *testing.T) (*httptest.Server, *pool.Pool) {
	t.Helper()
	mocks := []*testutil.MockUpstream{testutil.NewMock(), testutil.NewMock(), testutil.NewMock()}
	for _, m := range mocks {
		t.Cleanup(m.Close)
	}
	cfg := &config.Config{
		AuthTokens:         []string{"tok-multi-0", "tok-multi-1", "tok-multi-2"},
		ListenAddr:         "127.0.0.1:3457",
		RotationInterval:   time.Hour,
		RequestTimeout:     15 * time.Minute,
		SessionCallTimeout: 5 * time.Second,
		RegistryRefresh:    6 * time.Hour,
		SlotsPerAccount:    1,
		QueueWait:          30 * time.Second,
		QueueDepth:         16,
	}
	var clients []*upstream.Client
	var sessions []*session.Manager
	for i, m := range mocks {
		cfg.UpstreamBaseURL = m.URL()
		client, err := upstream.New(cfg.AuthTokens[i], cfg)
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, client)
		sessions = append(sessions, session.NewManager(client))
	}
	reg := registry.New(cfg, nil)
	reg.LoadFallback()
	p, err := pool.New(cfg, clients, sessions, reg)
	if err != nil {
		t.Fatal(err)
	}
	d := dashboard.New(func() *config.Config { return cfg }, p, reg, nil, nil)
	mux := http.NewServeMux()
	mux.Handle("GET /admin/api/tokens", d.APIHandler("tokens"))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, p
}

// tokenCards decodes the tokens payload rows for one view.
func tokenCards(t *testing.T, url string) []map[string]any {
	t.Helper()
	body := getJSON(t, url)
	raw, _ := body["tokens"].([]any)
	cards := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		card, _ := r.(map[string]any)
		if card == nil {
			t.Fatalf("tokens row is not an object: %v", r)
		}
		cards = append(cards, card)
	}
	return cards
}

// TestTokensPayloadShowsThreeRows proves the roster read path never assumes
// one account: all three lanes render with per-lane queue telemetry, on both
// the full and the live view.
func TestTokensPayloadShowsThreeRows(t *testing.T) {
	ts, _ := multiTokenServer(t)

	for _, url := range []string{ts.URL + "/admin/api/tokens", ts.URL + "/admin/api/tokens?view=live"} {
		cards := tokenCards(t, url)
		if len(cards) != 3 {
			t.Fatalf("%s: tokens rows = %d, want 3", url, len(cards))
		}
		for i, card := range cards {
			for _, key := range []string{"live_turns", "queued_waiters", "oldest_waiter_ms"} {
				if _, ok := card[key]; !ok {
					t.Errorf("%s: row %d missing %q: %v", url, i, key, card)
				}
			}
		}
	}
}

// TestTokensPayloadIsolatesSaturatedLane proves per-lane independence in the
// roster view: the account holding the live turn reports live_turns=1 while
// the other two still read 0 — one busy account never paints the pool busy.
func TestTokensPayloadIsolatesSaturatedLane(t *testing.T) {
	ts, p := multiTokenServer(t)
	const model = "deepseek/deepseek-v4-flash"

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	holder, err := p.Acquire(ctx, model)
	if err != nil {
		t.Fatalf("holder acquire: %v", err)
	}
	t.Cleanup(func() { p.LeaseRelease(holder) })
	if holder.Token != 0 {
		t.Fatalf("holder token = %d, want 0 (strict index order)", holder.Token)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		cards := tokenCards(t, ts.URL+"/admin/api/tokens")
		if len(cards) != 3 {
			t.Fatalf("tokens rows = %d, want 3", len(cards))
		}
		live0, _ := cards[0]["live_turns"].(float64)
		live1, _ := cards[1]["live_turns"].(float64)
		live2, _ := cards[2]["live_turns"].(float64)
		if live0 == 1 && live1 == 0 && live2 == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("roster never isolated the holder: live_turns=%v/%v/%v",
				cards[0]["live_turns"], cards[1]["live_turns"], cards[2]["live_turns"])
		}
		time.Sleep(10 * time.Millisecond)
	}
}
