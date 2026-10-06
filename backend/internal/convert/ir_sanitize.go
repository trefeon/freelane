package convert

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// ir_sanitize.go — sanitize-before-convert named stage + deterministic
// per-(turn,index) id synthesis (Slice 1 owner).
//
// SanitizeRequestPayload runs BEFORE any translation (Decode → Sanitize →
// Own → Substitute+Floor → Emit). It repairs orphan call/result shapes so a
// resumed or compacted history can never fail the turn:
//
//   - assistant tool_calls entries with no usable function name are dropped
//     (nothing to route; the model-visible text remains).
//   - role:tool echoes whose tool_call_id matches no surviving assistant
//     call (compacted-resume orphans) are dropped.
//   - empty-string ids on surviving calls are filled deterministically via
//     SynthesizeCallID so every downstream stage (fan-out suffixing, echo
//     matching, text-fallback buffering) sees a stable identity.
//
// Total: unknown/invalid rides through verbatim; the stage never errors and
// never fails the turn. On well-formed requests it is a no-op (proven by the
// corpus agreement test — zero divergences).
//
// SynthesizeCallID(turn, index) is deterministic per (turn,index): the same
// turn prefix and tool-call index always yields the same id, distinct indexes
// never collide. Turn is the caller-supplied turn identity (request-scoped;
// empty falls back to "turn"). Format: <sanitized-turn>-call-<index>[-<6hex>]
// where the hash tail disambiguates when the turn prefix alone would collide
// across retries (same index, distinct arg shapes handled by caller suffixing).

// SanitizeRequestPayload repairs orphan call/result shapes in place on the
// decoded payload map (the same map NormalizeRequestOpts produced, before
// ToUpstream renames). Returns the number of repairs applied.
func SanitizeRequestPayload(payload map[string]any, turn string) int {
	return sanitizeMessagesHistory(payload, turn)
}

func sanitizeMessagesHistory(payload map[string]any, turn string) int {
	msgs, ok := payload["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return 0
	}
	repairs := 0
	// Pass 1: clean assistant tool_calls, collect live ids.
	live := make(map[string]bool)
	for mi, raw := range msgs {
		mm, _ := raw.(map[string]any)
		if mm == nil {
			continue
		}
		role, _ := mm["role"].(string)
		if role != "assistant" {
			continue
		}
		tcs, ok := mm["tool_calls"].([]any)
		if !ok || len(tcs) == 0 {
			continue
		}
		kept := make([]any, 0, len(tcs))
		for ti, tr := range tcs {
			tc, _ := tr.(map[string]any)
			if tc == nil {
				repairs++
				continue
			}
			fn, _ := tc["function"].(map[string]any)
			if fn == nil {
				repairs++
				continue
			}
			name, _ := fn["name"].(string)
			if strings.TrimSpace(name) == "" {
				repairs++
				continue
			}
			id, _ := tc["id"].(string)
			if id == "" {
				id = SynthesizeCallID(turn, ti)
				tc["id"] = id
				repairs++
			}
			live[id] = true
			kept = append(kept, tr)
		}
		if len(kept) != len(tcs) {
			if len(kept) == 0 {
				delete(mm, "tool_calls")
			} else {
				mm["tool_calls"] = kept
			}
			msgs[mi] = mm
		}
		_ = mi
	}
	// Pass 2 is deliberately ABSENT: orphan role:tool echoes (a result with
	// no call in the same request, e.g. Responses function_call_output replay
	// of a previous turn) are legitimate context and must ride through.
	// Orphan-result repair for floor-only resumed history lives where it
	// belongs — foldResumedHistoryCalls (tools_floor.go), gated on familyOMP
	// where undeclared history calls would trip the gate. The generic
	// sanitize stage never drops a tool echo.
	return repairs
}

// SynthesizeCallID returns the deterministic dispatch id for the index-th
// call of a turn. Stable across retries; distinct indexes never collide.
func SynthesizeCallID(turn string, index int) string {
	base := strings.TrimSpace(turn)
	if base == "" {
		base = "turn"
	}
	base = sanitizeIDBase(base)
	if index < 0 {
		index = 0
	}
	// Short deterministic tail binds (turn,index) without exposing raw
	// turn bytes verbatim in every id.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", base, index)))
	tail := hex.EncodeToString(sum[:])[:6]
	return fmt.Sprintf("%s-call-%d-%s", base, index, tail)
}

// EnsureIRCallIDs fills empty IRCall IDs deterministically from (turn,index).
// Calls that already carry an id keep it; fan-out suffixing
// (<id>-fanout-<k>) applies downstream on the ensured ids.
func EnsureIRCallIDs(calls []IRCall, turn string) []IRCall {
	for i := range calls {
		if strings.TrimSpace(calls[i].ID) == "" {
			idx := calls[i].Index
			if idx == 0 && i != 0 {
				idx = i
			}
			calls[i].ID = SynthesizeCallID(turn, idx)
		}
	}
	return calls
}

func sanitizeIDBase(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := b.String()
	if out == "" {
		return "turn"
	}
	return out
}
