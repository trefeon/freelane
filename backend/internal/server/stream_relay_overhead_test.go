package server

// Relay overhead budget: pins the per-chunk cost the proxy ADDS between
// upstream and client on the OpenAI streaming hot path (relayStream +
// SanitizeChunkMapped + chunkRewriter.rewrite + EncodeSSE + relayReadLoop).
//
// Pattern: measure a raw passthrough baseline (io.Copy of the same SSE
// body into the same discarding writer) and the full relay over the same
// body, then pin the DIFFERENCE per chunk. The upstream body is plain-text
// chunks, so every frame takes both fast paths (sanitize fast path in
// convert/sse.go, byte-preserving rewrite fast path in
// openai_chunk_pipeline.go) — the steady-state cost of a text stream.
//
// Hermetic on purpose: in-memory upstream, discarding client, no network,
// so the test measures CPU added by the relay, not I/O. Budgets carry wide
// headroom over measured hardware so the test pins regressions
// (a reintroduced second decode, a per-chunk marshal/copy), not machine
// speed.

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

// relayOverheadChunks is the stream length per relay iteration: large enough
// that per-chunk division smooths timer granularity, small enough to stay
// fast on shared CI runners.
const relayOverheadChunks = 200

// TestRelayAddedLatencyBudget pins the relay's added wall-clock cost per
// chunk against a raw-copy baseline of the same bytes.
func TestRelayAddedLatencyBudget(t *testing.T) {
	ss := benchUpstreamStream(relayOverheadChunks)
	s := testRelayServer()

	// Warmup: page in the relay path (scanner buffer, extractor, maps)
	// so the timed iterations measure steady state, not first touch.
	s.relayStream(context.Background(), &discardWriter{}, strings.NewReader(ss), &relayStats{}, time.Now())

	const iters = 5

	// The raw copy is ~100x cheaper than the relay, so it runs 20x the
	// iterations to lift it above timer granularity; the comparison
	// normalizes back to one relay run's worth of bytes.
	const baseIters = iters * 20
	baseStart := time.Now()
	for range baseIters {
		if _, err := io.Copy(&discardWriter{}, strings.NewReader(ss)); err != nil {
			t.Fatal(err)
		}
	}
	baseTotal := time.Since(baseStart) / baseIters * iters

	relayTotal := time.Duration(0)
	for range iters {
		stats := &relayStats{}
		start := time.Now()
		s.relayStream(context.Background(), &discardWriter{}, strings.NewReader(ss), stats, time.Now())
		relayTotal += time.Since(start)
		// Behavior pin: the budget run must still relay every chunk
		// untouched to a clean EOF — a "fast" relay that drops frames
		// fails here, not on the clock.
		if stats.chunks != relayOverheadChunks {
			t.Fatalf("relayed chunks = %d, want %d", stats.chunks, relayOverheadChunks)
		}
		if stats.aborted {
			t.Fatal("relay aborted a healthy in-memory stream")
		}
		if stats.bytes <= 0 {
			t.Fatal("relay wrote no bytes")
		}
	}

	added := relayTotal - baseTotal
	if added < 0 {
		added = 0
	}
	perChunk := added / time.Duration(iters*relayOverheadChunks)
	t.Logf("relay total=%v baseline=%v added=%v per-chunk=%v over %d chunks x %d iters",
		relayTotal, baseTotal, added, perChunk, relayOverheadChunks, iters)

	// Budget: 250us added per chunk. Measured ~7us on dev hardware;
	// the wide headroom absorbs slow/loaded CI runners while still
	// catching real regressions (a second json.Unmarshal per chunk costs
	// ~5-10us alone at this chunk size; a per-chunk marshal of an
	// untouched frame costs more).
	const perChunkBudget = 250 * time.Microsecond
	if perChunk > perChunkBudget {
		t.Errorf("added relay latency per chunk = %v, budget %v", perChunk, perChunkBudget)
	}
}

// TestRelayAllocsPerChunk pins the relay's allocation rate: the steady-state
// hot path performs one line copy (relayReadLoop), one decode
// (SanitizeChunkMapped) and one frame encode (EncodeSSE) per chunk, with no
// re-marshal of untouched frames. A creeping per-chunk allocation (buffered
// copies, repeated marshals) moves this number first.
func TestRelayAllocsPerChunk(t *testing.T) {
	ss := benchUpstreamStream(relayOverheadChunks)
	s := testRelayServer()

	allocs := testing.AllocsPerRun(relayOverheadChunks, func() {
		s.relayStream(context.Background(), &discardWriter{}, strings.NewReader(ss), &relayStats{}, time.Now())
	})
	perChunk := allocs / relayOverheadChunks
	t.Logf("allocs/run=%.1f per-chunk=%.2f over %d chunks", allocs, perChunk, relayOverheadChunks)

	// Budget: 60 allocs per chunk. Measured ~39 on dev hardware (map +
	// decode buffers + frame encode + scanner line copy, amortized over
	// 200 chunks); ~1.5x headroom for toolchain variance, tight enough
	// to catch an added per-chunk marshal/decode pair.
	const allocsPerChunkBudget = 60.0
	if perChunk > allocsPerChunkBudget {
		t.Errorf("relay allocs per chunk = %.2f, budget %.1f", perChunk, allocsPerChunkBudget)
	}
}
