package session

import (
	"context"
	"errors"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"net/http"
	"strings"
	"testing"
)

// 8d42f6d52 wire port: model_unavailable carrying dailyLimitReached is a
// STOP, never a fallback (Sol promo pool spent — the user was quoted this
// model's price and must be told it is used up, not silently moved).

func TestModelUnavailableDailyLimitStopsWithoutFallback(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	var createdModels []string
	mock.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			model := r.Header.Get("x-freebuff-model")
			createdModels = append(createdModels, model)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"status":"model_unavailable","requestedModel":"rare/model","dailyLimitReached":true,"availableHours":"9am-5pm"}`)
			return
		}
		http.NotFound(w, r)
	}

	mgr := newTestManager(t, mock)
	_, err := mgr.EnsureSessionForModel(context.Background(), "rare/model")
	if err == nil {
		t.Fatal("want terminal error on daily-limit model_unavailable, got nil")
	}
	var rle *upstream.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("want RateLimitError, got %T: %v", err, err)
	}
	if rle.Status != string(upstream.WireCodeModelUnavailable) {
		t.Errorf("Status = %q, want model_unavailable", rle.Status)
	}
	if !strings.Contains(rle.Body, "daily session limit spent") || !strings.Contains(rle.Body, "9am-5pm") {
		t.Errorf("Body = %q, want daily-limit STOP copy with availableHours", rle.Body)
	}
	if len(createdModels) != 1 || createdModels[0] != "rare/model" {
		t.Errorf("createdModels = %v, want exactly [rare/model] (no fallback create)", createdModels)
	}
}
