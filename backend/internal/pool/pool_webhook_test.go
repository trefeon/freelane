package pool

import (
	"context"
	"encoding/json"
	"fmt"
	"freebuff-proxy/backend/internal/notify"
	"freebuff-proxy/backend/internal/testutil"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestAcquireFiresPoolExhaustedWebhook verifies #48: when every token is
// rate-limited, Acquire surfaces the 429 AND fires the pool_exhausted
// webhook (one POST per event type per 5m — the second Acquire is
// throttled).
func TestAcquireFiresPoolExhaustedWebhook(t *testing.T) {
	var posts atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	mock := testutil.NewMock()
	defer mock.Close()
	mock.RateLimit = true

	p := newTestPool(t, mock)
	p.SetNotifier(notify.New(srv.URL, nil))

	_, err := p.Acquire(context.Background(), modelA)
	if err == nil {
		t.Fatal("Acquire succeeded, want rate-limit error")
		return
	}
	// The webhook POST is fire-and-forget: wait for it.
	testutil.WaitFor(t, 3*time.Second, func() bool { return posts.Load() == 1 },
		fmt.Sprintf("pool_exhausted webhook posts = %d, want 1", posts.Load()))

	// Second exhausted Acquire within the 5m throttle window: no new POST.
	_, _ = p.Acquire(context.Background(), modelA)
	time.Sleep(50 * time.Millisecond)
	if posts.Load() != 1 {
		t.Fatalf("webhook posts = %d, want still 1 (throttled)", posts.Load())
	}
}

// TestAcquireFiresPoolExhaustedPayload checks the event contract: event
// name, model, message, RFC3339 timestamp.
func TestAcquireFiresPoolExhaustedPayload(t *testing.T) {
	var got atomic.Value // notify.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev notify.Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err == nil {
			got.Store(ev)
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()

	mock := testutil.NewMock()
	defer mock.Close()
	mock.RateLimit = true

	p := newTestPool(t, mock)
	p.SetNotifier(notify.New(srv.URL, nil))
	_, _ = p.Acquire(context.Background(), modelA)

	testutil.WaitFor(t, 3*time.Second, func() bool {
		ev, ok := got.Load().(notify.Event)
		return ok && ev.Event != ""
	}, "webhook payload never arrived")
	ev := got.Load().(notify.Event)
	if ev.Event != "pool_exhausted" || ev.Model != modelA || ev.TokenIndex != 0 {
		t.Fatalf("event = %+v, want pool_exhausted for model %s", ev, modelA)
	}
	if _, err := time.Parse(time.RFC3339, ev.Timestamp); err != nil {
		t.Fatalf("timestamp %q not RFC3339", ev.Timestamp)
	}
}

// TestCooldownTokenBanFiresWebhook verifies #48: classifying a ban fires
// the token_banned webhook with the 1-based token index (both the Acquire
// fail-path and the CooldownTokenBan path through the same sender).
func TestCooldownTokenBanFiresWebhook(t *testing.T) {
	var got atomic.Value // notify.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev notify.Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err == nil {
			got.Store(ev)
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()

	mock := testutil.NewMock()
	defer mock.Close()
	mock.Ban = true

	p := newTestPool(t, mock)
	p.SetNotifier(notify.New(srv.URL, nil))

	_, err := p.Acquire(context.Background(), modelA)
	if err == nil {
		t.Fatal("Acquire succeeded, want ban error")
		return
	}
	testutil.WaitFor(t, 3*time.Second, func() bool {
		ev, ok := got.Load().(notify.Event)
		return ok && ev.Event != ""
	}, "token_banned webhook never arrived")
	ev := got.Load().(notify.Event)
	if ev.Event != "token_banned" {
		t.Fatalf("event = %q, want token_banned", ev.Event)
	}
	if ev.TokenIndex != 1 {
		t.Errorf("token_index = %d, want 1 (1-based pooled index)", ev.TokenIndex)
	}
}
