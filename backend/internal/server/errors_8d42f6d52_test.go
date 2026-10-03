package server

import (
	"freebuff-proxy/backend/internal/upstream"
	"net/http"
	"strings"
	"testing"
	"time"
)

// 8d42f6d52 wire port: model_unavailable carrying the daily session limit
// (Sol promo, dailyLimitReached) surfaces as 429 code model_unavailable —
// a STOP with the daily copy, never a silent fallback or a generic 502.

func TestWriteErrorModelUnavailableDailyLimit(t *testing.T) {
	err := &upstream.RateLimitError{
		Status:     string(upstream.WireCodeModelUnavailable),
		Model:      "openai/gpt-6.1-sol",
		RetryAfter: time.Minute,
		Body:       "model 'openai/gpt-6.1-sol' daily session limit spent (dailyLimitReached) (available 9am-5pm) — pick another model or wait, rather than being moved silently",
	}
	status, _, body := errorResponse(t, err)
	if status != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", status)
	}
	if body.Error.Code != "model_unavailable" {
		t.Errorf("code = %q, want model_unavailable", body.Error.Code)
	}
	if !strings.Contains(body.Error.Message, "daily session limit spent") {
		t.Errorf("message = %q, want daily-limit STOP copy", body.Error.Message)
	}
}
