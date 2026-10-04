package server

// LB-12 regression: reshapeFlush leaves all-empty buffers uncleared — a
// name-only fragment (never followed by argument bytes, e.g. a stream that
// dies between fragments) keeps the index buffered forever. The NEXT
// terminal chunk re-processes the stale entry. Pre-fix, the
// injected==false && suppressed==false exit returned without clearing.

import "testing"

func TestReshapeFlushClearsAllEmpty(t *testing.T) {
	rw := newChunkRewriter(&relayStats{toolMap: splitStreamMapper(t)})
	// Name-only fragment: records index ownership, buffers zero arg bytes.
	if rw.reshapeBuffer(toolCallFragment("call_1", "read_files", "")) {
		t.Fatalf("reshapeBuffer(name-only) mutated the chunk, want no-op")
	}
	term := splitTerminalChunk()
	if rw.reshapeFlush(term) {
		t.Fatalf("reshapeFlush(all-empty) = true, want false (nothing to inject)")
	}
	if len(rw.reshapeBuf) != 0 {
		t.Fatalf("reshapeBuf len = %d after all-empty flush, want 0 (cleared)", len(rw.reshapeBuf))
	}
	// A second terminal chunk must not re-process the stale entry either.
	if rw.reshapeFlush(splitTerminalChunk()) {
		t.Fatalf("second reshapeFlush = true, want false (buffer already cleared)")
	}
}
