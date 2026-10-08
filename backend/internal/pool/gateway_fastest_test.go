package pool

import (
	"io"
	"strings"
	"testing"
	"time"
)

// TestTurnBodyRecordsTTFBOnce pins the recording mechanism itself: the lane's
// TTFB is stamped on the FIRST read that returns bytes and never again, so a
// long stream cannot keep re-timing itself and drag the estimate down. The
// clock is injected (start is an explicit field), so this is deterministic —
// no wall-clock race.
func TestTurnBodyRecordsTTFBOnce(t *testing.T) {
	entry := &tokenEntry{}
	b := &turnBody{
		ReadCloser: io.NopCloser(strings.NewReader("hello world")),
		entry:      entry,
		start:      time.Now().Add(-10 * time.Millisecond),
	}
	buf := make([]byte, 4)
	if n, err := b.Read(buf); err != nil || n != 4 {
		t.Fatalf("first Read = %d, %v", n, err)
	}
	first, ok := entry.ttfb.mean()
	if !ok {
		t.Fatal("TTFB not recorded on the first read")
	}
	if _, err := io.ReadAll(b); err != nil {
		t.Fatalf("drain: %v", err)
	}
	second, _ := entry.ttfb.mean()
	if second != first {
		t.Fatalf("TTFB changed on later reads: %v -> %v (must be recorded once)", first, second)
	}
}

// TestTurnBodyIgnoresEmptyStream pins that a stream which yields no bytes has
// no first byte to time: the lane stays Cold rather than recording an instant
// 0 TTFB, which would rank it as the fastest lane in the pool.
func TestTurnBodyIgnoresEmptyStream(t *testing.T) {
	entry := &tokenEntry{}
	b := &turnBody{
		ReadCloser: io.NopCloser(strings.NewReader("")),
		entry:      entry,
		start:      time.Now().Add(-10 * time.Millisecond),
	}
	if _, err := io.ReadAll(b); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if _, ok := entry.ttfb.mean(); ok {
		t.Fatal("zero-byte stream recorded a TTFB, want the lane to stay cold")
	}
}

// TestTTFBEWMAFirstSampleSeeds pins the estimator's contract: the first
// sample seeds the mean (so a genuinely fast lane is not averaged away from
// zero), later samples blend at alpha 1/4, and a non-advancing clock is
// ignored rather than recorded as instant.
func TestTTFBEWMAFirstSampleSeeds(t *testing.T) {
	var e ttfbEWMA
	if _, ok := e.mean(); ok {
		t.Fatal("fresh recorder reported a sample, want none (cold)")
	}
	e.record(0)
	if _, ok := e.mean(); ok {
		t.Fatal("a non-advancing sample was recorded, want ignored")
	}
	e.record(200 * time.Millisecond)
	got, ok := e.mean()
	if !ok || got != 200*time.Millisecond {
		t.Fatalf("mean after one sample = %v (ok=%v), want 200ms", got, ok)
	}
	e.record(100 * time.Millisecond)
	blended, _ := e.mean()
	if blended <= 100*time.Millisecond || blended >= got {
		t.Fatalf("mean after a faster sample = %v, want strictly between 100ms and %v", blended, got)
	}
}
