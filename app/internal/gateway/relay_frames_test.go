// Ported from backend/internal/server/relay_protocol_fixes_test.go (M0 slice 6).

package gateway

// Ordered SSE frame parsing shared by the ported relay suites. Only the
// frame helpers travel with this slice; the protocol-fix suites that used
// them on the Anthropic/Responses surfaces stay with their slices.

import (
	"encoding/json"
	"strings"
	"testing"
)

// sseFrame is one parsed SSE event (event: field + data JSON).
type sseFrame struct {
	event string
	data  map[string]any
}

// collectSSEFrames parses an SSE body into ordered frames. Comment lines
// (": ...") are ignored; "data: [DONE]" is ignored.
func collectSSEFrames(t *testing.T, body string) []sseFrame {
	t.Helper()
	var out []sseFrame
	curEvent := ""
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(line, "event:"):
			curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			jsonStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if jsonStr == "[DONE]" || !strings.HasPrefix(jsonStr, "{") {
				curEvent = ""
				continue
			}
			var dm map[string]any
			if err := json.Unmarshal([]byte(jsonStr), &dm); err != nil {
				t.Fatalf("invalid SSE data line %q: %v", jsonStr, err)
			}
			out = append(out, sseFrame{event: curEvent, data: dm})
			curEvent = ""
		}
	}
	return out
}
