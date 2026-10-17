// Ported from backend/internal/server/openai_stream.go (M0 slice 7).

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"freelane/app/internal/convert"
)

// relayJSON drains the upstream SSE stream through the accumulator and
// writes one chat.completion JSON response. On any decode or stream error
// nothing is written and a 502 is returned (the client asked for a single
// response; a partial one would be worse than none).
func (s *Server) relayJSON(ctx context.Context, w http.ResponseWriter, r io.Reader, stats *relayStats, chatStart time.Time) {
	// M0 slice 7: the Options wiring (s.convertOptions) is omitted —
	// convert.DefaultOptions() carries the legacy no-env defaults until the
	// config slice supplies config-derived Options.
	acc := convert.NewAccumulatorOpts(convert.DefaultOptions())
	// Override the upstream model in the response with the id the client
	// sees (its own requested spelling on the lane path; the served id when
	// no requested id is known).
	if stats.displayModel() != "" {
		acc.SetRequestedModel(stats.displayModel())
	}
	// Track whether the upstream stream carried any native delta.tool_calls
	// fragment: when it did, the accumulator skips XML extraction, so the
	// delivered tool_calls are native and an upstream "stop" is deliberate.
	// The XML-extraction finish flip below must then stay off — a native
	// tool-call response keeps its upstream finish_reason (pinned by
	// TestChatNonStream). When NO native fragment was seen, delivered calls
	// can only be extracted ones, which pair with an upstream "stop".
	sawNativeToolCalls := false
	probe := func(line []byte) {
		if bytes.Contains(line, []byte(`"tool_calls":[{`)) {
			sawNativeToolCalls = true
		}
	}
	if err := drainUpstream(ctx, r, acc, stats, chatStart, probe); err != nil {
		stats.aborted = true
		if errors.Is(err, errDrainUpstreamDecode) {
			s.writeJSONError(w, http.StatusBadGateway,
				"failed to decode upstream stream: "+errDrainCause(err), "server_error", "upstream_unavailable")
		} else {
			s.writeJSONError(w, http.StatusBadGateway,
				"upstream stream error: "+errDrainCause(err), "server_error", "upstream_unavailable")
		}
		return
	}
	out := acc.Finish()
	// Align finish_reason with the tool_calls actually delivered: XML-
	// extracted calls carried in message.tool_calls with an upstream "stop"
	// (accumulator Finish) must read "tool_calls" (parity with the
	// streaming path's flip), and a "tool_calls" finish with no delivered
	// calls reads "stop".
	var comp map[string]any
	if bytes.Contains(out, []byte(`"tool_calls"`)) || bytes.Contains(out, []byte(`"finish_reason":"tool_calls"`)) {
		if json.Unmarshal(out, &comp) == nil {
			changed := false
			// Restore client tool names before the finish_reason alignment
			// below reads the delivered tool_calls.
			if stats.toolMap.FromUpstreamChunk(comp) {
				changed = true
			}
			if rawChoices, ok := comp["choices"].([]any); ok {
				for _, raw := range rawChoices {
					choice, _ := raw.(map[string]any)
					if choice == nil {
						continue
					}
					fr, _ := choice["finish_reason"].(string)
					msg, _ := choice["message"].(map[string]any)
					if msg == nil {
						continue
					}
					tcs, _ := msg["tool_calls"].([]any)
					switch {
					case len(tcs) == 0 && fr == "tool_calls":
						choice["finish_reason"] = "stop"
						changed = true
					case len(tcs) > 0 && fr == "stop" && !sawNativeToolCalls:
						choice["finish_reason"] = "tool_calls"
						changed = true
					}
				}
			}
			if changed {
				if b, err := json.Marshal(comp); err == nil {
					out = b
				}
			}
		}
	}
	// Stamp the client-visible model onto the non-streaming response body:
	// the client's own requested id on the lane path (the upstream truth
	// rides X-Freelane-Served-Model + the usage records). The legacy
	// ordering — before the reasoning-cache block, so the cache also keys
	// on the same id — is preserved for when that block lands.
	if want := stats.displayModel(); want != "" {
		var comp map[string]any
		if json.Unmarshal(out, &comp) == nil {
			if cur, _ := comp["model"].(string); cur != want {
				comp["model"] = want
				if b, err := json.Marshal(comp); err == nil {
					out = b
				}
			}
		}
	}
	stats.bytes = len(out)
	// Capture the accumulated usage total for the spend ledger (#122);
	// only adopt when the response actually carries a usage block.
	var usageObj struct {
		Usage any `json:"usage"`
	}
	if json.Unmarshal(out, &usageObj) == nil && usageObj.Usage != nil {
		stats.setUsage(usageObj.Usage)
	}
	// M0 slice 7: the reasoning-cache ingest (s.reasoningCache.Put of the
	// assembled turn) is omitted — lands with the reasoning-cache slice.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// errDrainCause strips the drainUpstream sentinel wrapper so relays build
// their protocol envelope from the underlying accumulator/scanner error.
func errDrainCause(err error) string {
	return strings.TrimPrefix(err.Error(), errDrainUpstreamDecode.Error()+": ")
}
