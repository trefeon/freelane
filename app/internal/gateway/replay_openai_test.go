package gateway_test

// Ported from backend/internal/server/replay_openai_test.go (the frame-level
// SSE helpers) and backend/internal/server/server_test.go:116-120 (chunk).
// Only the helpers the ported conformance replays reference are carried over;
// the replay tests themselves stay on the old tree and are not part of this
// slice.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// --- frame-level SSE helpers -------------------------------------------------

// collectOpenAIFrames parses an OpenAI chat SSE body into ordered data
// frames. Comment lines are skipped; a "data: [DONE]" line sets done.
func collectOpenAIFrames(t *testing.T, body string) (frames []map[string]any, done bool) {
	t.Helper()
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
		if line == "[DONE]" {
			done = true
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("SSE frame is not a JSON object: %v: %q", err, line)
		}
		frames = append(frames, m)
	}
	return frames, done
}

// openAIChoice returns choice 0's object, or nil when the frame carries none.
func openAIChoice(f map[string]any) map[string]any {
	choices, _ := f["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	ch, _ := choices[0].(map[string]any)
	return ch
}

// openAIDelta returns choice 0's delta, or nil when absent.
func openAIDelta(f map[string]any) map[string]any {
	ch := openAIChoice(f)
	if ch == nil {
		return nil
	}
	d, _ := ch["delta"].(map[string]any)
	return d
}

// openAIFinish returns choice 0's finish_reason when it is a non-empty string.
func openAIFinish(f map[string]any) (string, bool) {
	ch := openAIChoice(f)
	if ch == nil {
		return "", false
	}
	fr, _ := ch["finish_reason"].(string)
	return fr, fr != ""
}

// openAIUsage returns the frame's usage object, or nil.
func openAIUsage(f map[string]any) map[string]any {
	u, _ := f["usage"].(map[string]any)
	return u
}

// findTerminalFinish returns the LAST non-empty finish_reason observed in the
// stream — the terminal one a client assembles its turn from.
func findTerminalFinish(frames []map[string]any) (string, bool) {
	var fr string
	found := false
	for _, f := range frames {
		if s, ok := openAIFinish(f); ok {
			fr, found = s, true
		}
	}
	return fr, found
}

// chunk renders one OpenAI-style SSE chat chunk with the shared id/model.
// Ported from backend/internal/server/server_test.go:116-120.
func chunk(id string, created int64, payload string) string {
	return `{"id":"` + id + `","object":"chat.completion.chunk","created":` +
		fmt.Sprintf("%d", created) + `,"model":"` + modelA + `",` + payload + `}`
}
