// Ported from backend/internal/server/stream_shared.go (M0 slice 7).

package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"freelane/app/internal/convert"
)

// errDrainUpstreamDecode marks an accumulator decode failure inside
// drainUpstream; relays build their own protocol envelope from it.
var errDrainUpstreamDecode = errors.New("upstream decode")

// errDrainUpstreamScan marks a scanner/stream error inside drainUpstream.
var errDrainUpstreamScan = errors.New("upstream stream")

// drainUpstream drains one upstream SSE stream into acc: scanner setup with
// the shared maxStreamLine buffer, acc.Add's per-chunk error surface, and
// the scanner.Err + ctx.Err guards. onLine, when given, runs on every raw
// line BEFORE it is fed to the accumulator (used by the OpenAI relay's
// native-tool-call probe). The caller only shapes the error response after
// a non-nil return.
//
// M0 slice 7: the first-line TTFB phase timing
// (phasetiming.FromContext(ctx).Since(phasetiming.UpstreamTTFBMS, chatStart))
// is omitted — lands with the phase-timing slice; the first-line flag that
// existed only to gate it goes with it.
func drainUpstream(ctx context.Context, r io.Reader, acc *convert.Accumulator, stats *relayStats, chatStart time.Time, onLine ...func([]byte)) error {
	scanner := bufio.NewScanner(r)
	raw := scannerBufPool.Get().(*[]byte)
	defer scannerBufPool.Put(raw)
	scanner.Buffer(*raw, maxStreamLine)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			// relay marks the turn aborted instead of shaping the
			// truncated prefix as a complete stop/tool_calls turn.
			return err
		}
		line := scanner.Bytes()
		for _, hook := range onLine {
			hook(line)
		}
		if err := acc.Add(line); err != nil {
			return fmt.Errorf("%w: %v", errDrainUpstreamDecode, err)
		}
		stats.chunks++
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() == nil {
			return fmt.Errorf("%w: %v", errDrainUpstreamScan, err)
		}
		return ctx.Err()
	}
	return nil
}
