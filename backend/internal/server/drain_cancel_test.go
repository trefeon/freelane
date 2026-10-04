package server

// LB-6 regression: drainUpstream must surface a mid-drain client cancel as
// an error, not a clean EOF. Pre-fix, `if ctx.Err() != nil { return nil }`
// let the relay shape the truncated turn as a complete stop/tool_calls turn
// (aborted never set, fake FINISH downstream).

import (
	"context"
	"freebuff-proxy/backend/internal/convert"
	"strings"
	"testing"
	"time"
)

func TestDrainUpstreamCancelIsError(t *testing.T) {
	lines := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
	t.Run("cancelled before drain", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		acc := convert.NewAccumulator()
		if err := drainUpstream(ctx, strings.NewReader(lines), acc, &relayStats{}, time.Now()); err == nil {
			t.Fatalf("drainUpstream(cancelled) = nil, want context error (truncated turn, not clean EOF)")
		}
	})
	t.Run("cancel mid-drain", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		acc := convert.NewAccumulator()
		hook := func([]byte) { cancel() }
		if err := drainUpstream(ctx, strings.NewReader(lines), acc, &relayStats{}, time.Now(), hook); err == nil {
			t.Fatalf("drainUpstream(mid-drain cancel) = nil, want context error")
		}
	})
	t.Run("clean drain stays nil", func(t *testing.T) {
		acc := convert.NewAccumulator()
		if err := drainUpstream(context.Background(), strings.NewReader(lines), acc, &relayStats{}, time.Now()); err != nil {
			t.Fatalf("drainUpstream(clean) = %v, want nil", err)
		}
	})
}
