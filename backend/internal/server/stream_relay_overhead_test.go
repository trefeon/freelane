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
	"encoding/json"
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
// hot path performs one pooled line copy (relayReadLoop), one typed decode
// (TryFastChunk) and one zero-alloc frame encode (WriteSSE) per chunk, with
// no map decode and no re-marshal of untouched frames. A creeping per-chunk
// allocation (buffered copies, repeated marshals) moves this number first.
func TestRelayAllocsPerChunk(t *testing.T) {
	ss := benchUpstreamStream(relayOverheadChunks)
	s := testRelayServer()

	allocs := testing.AllocsPerRun(relayOverheadChunks, func() {
		s.relayStream(context.Background(), &discardWriter{}, strings.NewReader(ss), &relayStats{}, time.Now())
	})
	perChunk := allocs / relayOverheadChunks
	t.Logf("allocs/run=%.1f per-chunk=%.2f over %d chunks", allocs, perChunk, relayOverheadChunks)

	// Budget: 25 allocs per chunk. Measured ~12.5 on dev hardware (typed
	// decode + pooled line buffers + capture appends, amortized over 200
	// chunks); ~2x headroom for toolchain variance, tight enough to catch
	// a reintroduced map decode or per-chunk marshal.
	const allocsPerChunkBudget = 25.0
	if perChunk > allocsPerChunkBudget {
		t.Errorf("relay allocs per chunk = %.2f, budget %.1f", perChunk, allocsPerChunkBudget)
	}
}

// TestStructEventsByteIdentical pins Phase 4's core guarantee: struct-encoded
// hot events marshal byte-for-byte identically to the map literals they
// replace (encoding/json sorts map keys; struct fields are declared in
// sorted order). Any drift fails here, not in a client stream.
func TestStructEventsByteIdentical(t *testing.T) {
	marshal := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cases := []struct {
		name string
		mapv map[string]any
		strv any
	}{
		{"text_delta",
			map[string]any{"type": "content_block_delta", "index": 3, "delta": map[string]any{"type": "text_delta", "text": "hi <there>"}},
			anthropicDeltaEvent[anthropicTextDelta]{Delta: anthropicTextDelta{Text: "hi <there>", Type: "text_delta"}, Index: 3, Type: "content_block_delta"}},
		{"thinking_delta",
			map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": "hmm"}},
			anthropicDeltaEvent[anthropicThinkingDelta]{Delta: anthropicThinkingDelta{Thinking: "hmm", Type: "thinking_delta"}, Index: 0, Type: "content_block_delta"}},
		{"input_json_delta",
			map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"a":1}`}},
			anthropicDeltaEvent[anthropicInputJSONDelta]{Delta: anthropicInputJSONDelta{PartialJSON: `{"a":1}`, Type: "input_json_delta"}, Index: 1, Type: "content_block_delta"}},
		{"output_text_delta",
			map[string]any{"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": "hi"},
			responsesTextDeltaEvent{ContentIndex: 0, Delta: "hi", ItemID: "msg_1", OutputIndex: 0, Type: "response.output_text.delta"}},
		{"function_args_delta",
			map[string]any{"type": "response.function_call_arguments.delta", "item_id": "fc_1", "output_index": 1, "delta": `{"x":1}`},
			responsesArgsDeltaEvent{Delta: `{"x":1}`, ItemID: "fc_1", OutputIndex: 1, Type: "response.function_call_arguments.delta"}},
		{"custom_input_delta",
			map[string]any{"type": "response.custom_tool_call_input.delta", "item_id": "fc_1", "output_index": 1, "delta": `{"x":1}`},
			responsesArgsDeltaEvent{Delta: `{"x":1}`, ItemID: "fc_1", OutputIndex: 1, Type: "response.custom_tool_call_input.delta"}},
	}
	for _, tc := range cases {
		if got, want := marshal(tc.strv), marshal(tc.mapv); got != want {
			t.Errorf("%s: struct = %s, map = %s", tc.name, got, want)
		}
	}
}
