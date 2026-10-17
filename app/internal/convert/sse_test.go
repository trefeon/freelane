// Ported from backend/internal/convert/convert_stream_test.go and
// backend/internal/convert/stream_completeness_test.go (M0 slice 6).
// mustJSON is the package-wide test helper ported into xml_test.go; decode
// (also from legacy convert_test.go) is kept local to this file.

package convert

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// decode parses JSON bytes into a map, failing the test on error.
func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal %q: %v", b, err)
	}
	return m
}

func TestEncodeSSE(t *testing.T) {
	payload := mustJSON(t, map[string]any{"id": "x", "choices": []any{}})
	frame := EncodeSSE(payload)
	want := "data: " + string(payload) + "\n\n"
	if string(frame) != want {
		t.Fatalf("frame = %q, want %q", frame, want)
	}
	if inner := strings.TrimSuffix(strings.TrimPrefix(string(frame), "data: "), "\n\n"); strings.Contains(inner, " ") {
		t.Fatalf("frame payload contains whitespace: %q", frame)
	}
	if !strings.HasSuffix(string(frame), "\n\n") {
		t.Fatalf("frame does not end with \\n\\n: %q", frame)
	}
}

func TestDONE(t *testing.T) {
	if string(DONE) != "data: [DONE]\n\n" {
		t.Fatalf("DONE = %q, want %q", DONE, "data: [DONE]\n\n")
	}
}

func TestErrorChunk(t *testing.T) {
	frame := ErrorChunk("boom", "E1")
	want := `data: ` + string(mustJSON(t, map[string]any{
		"error": map[string]any{"message": "boom", "type": "upstream_error", "code": "E1"},
	})) + "\n\n"
	if string(frame) != want {
		t.Fatalf("ErrorChunk = %q, want %q", frame, want)
	}
	frame = ErrorChunk("boom", "")
	if strings.Contains(string(frame), "code") {
		t.Fatalf("code key present without code: %q", frame)
	}
	if !strings.HasSuffix(string(frame), "\n\n") {
		t.Fatalf("missing trailing newline: %q", frame)
	}
}

func TestSanitizeChunk(t *testing.T) {
	t.Run("drop empty choice chunk", func(t *testing.T) {
		out, drop := SanitizeChunk(mustJSON(t, map[string]any{"id": "x", "choices": []any{}}))
		if !drop || out != nil {
			t.Fatalf("drop = %v, out = %q; want drop with nil out", drop, out)
		}
	})

	t.Run("keep usage-only chunk", func(t *testing.T) {
		out, drop := SanitizeChunk(mustJSON(t, map[string]any{
			"id": "x", "usage": map[string]any{"prompt_tokens": 1.0},
		}))
		if drop {
			t.Fatal("usage-only chunk dropped")
		}
		got := decode(t, out)
		if got["usage"].(map[string]any)["prompt_tokens"] != float64(1) {
			t.Fatalf("usage not preserved: %v", got["usage"])
		}
		if ch := got["choices"].([]any); len(ch) != 0 {
			t.Fatalf("choices = %v, want empty", ch)
		}
	})

	t.Run("defaults id object created model", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"choices":[{"delta":{"content":"hi"}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		if id, _ := got["id"].(string); !strings.HasPrefix(id, "chatcmpl-") {
			t.Fatalf("id = %q, want chatcmpl- prefix", id)
		}
		if got["object"] != "chat.completion.chunk" {
			t.Fatalf("object = %v", got["object"])
		}
		if c, _ := got["created"].(float64); c <= 0 {
			t.Fatalf("created = %v", got["created"])
		}
		if got["model"] != "" {
			t.Fatalf("model = %v, want empty", got["model"])
		}
	})

	t.Run("preserves reasoning_content separate from content", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"id":"c1","choices":[{"index":0,"delta":{"content":"","reasoning_content":"think step 1"}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		delta := got["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if delta["reasoning_content"] != "think step 1" {
			t.Fatalf("reasoning_content = %v", delta["reasoning_content"])
		}
		if delta["content"] != "" {
			t.Fatalf("content = %v, want empty (not merged with reasoning)", delta["content"])
		}
	})

	t.Run("normalizes openrouter reasoning to reasoning_content", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"id":"c1","choices":[{"index":0,"delta":{"content":"","reasoning":"mimo think step"}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		delta := got["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if delta["reasoning_content"] != "mimo think step" {
			t.Fatalf("reasoning_content = %v, want 'mimo think step'", delta["reasoning_content"])
		}
		if delta["reasoning"] != "mimo think step" {
			t.Fatalf("reasoning = %v, want 'mimo think step'", delta["reasoning"])
		}
		if delta["content"] != "" {
			t.Fatalf("content = %v, want empty", delta["content"])
		}
	})

	t.Run("null content removed", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"choices":[{"delta":{"content":null,"reasoning_content":"r"}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		delta := got["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if _, ok := delta["content"]; ok {
			t.Fatalf("null content key kept: %v", delta)
		}
		if delta["reasoning_content"] != "r" {
			t.Fatalf("reasoning_content = %v", delta["reasoning_content"])
		}
	})

	t.Run("data prefix and passthrough fields", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`data: {"id":"c1","object":"chat.completion.chunk","created":5,"model":"m","system_fingerprint":"fp","choices":[{"index":1,"delta":{"content":"x"},"finish_reason":"stop","logprobs":{"a":1}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		if got["id"] != "c1" || got["object"] != "chat.completion.chunk" || got["created"] != float64(5) ||
			got["model"] != "m" || got["system_fingerprint"] != "fp" {
			t.Fatalf("passthrough fields mangled: %v", got)
		}
		choice := got["choices"].([]any)[0].(map[string]any)
		if choice["index"] != float64(1) || choice["finish_reason"] != "stop" || choice["logprobs"] == nil {
			t.Fatalf("choice fields mangle: %v", choice)
			return
		}
	})

	t.Run("preserves in-band error chunk with map", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"id":"c1","error":{"message":"quota exceeded","type":"insufficient_quota","code":"quota_exceeded"}}`))
		if drop {
			t.Fatal("error chunk dropped")
		}
		got := decode(t, out)
		if got["id"] != "c1" {
			t.Fatalf("id = %v, want c1", got["id"])
		}
		errObj, ok := got["error"].(map[string]any)
		if !ok {
			t.Fatalf("error object = %v, want map", got["error"])
		}
		if errObj["message"] != "quota exceeded" || errObj["type"] != "insufficient_quota" || errObj["code"] != "quota_exceeded" {
			t.Fatalf("error obj mangled: %v", errObj)
		}
	})

	t.Run("preserves in-band error chunk with string", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"error":"upstream stream interrupted"}`))
		if drop {
			t.Fatal("error chunk with string dropped")
		}
		got := decode(t, out)
		errObj, ok := got["error"].(map[string]any)
		if !ok {
			t.Fatalf("error object = %v, want map", got["error"])
		}
		if errObj["message"] != "upstream stream interrupted" || errObj["type"] != "upstream_error" {
			t.Fatalf("error obj mangled: %v", errObj)
		}
	})

	t.Run("malformed and non-JSON lines dropped", func(t *testing.T) {
		for _, line := range []string{`{bad`, `data: {bad`, `hello`, `data: `, `: keep-alive`, ``} {
			out, drop := SanitizeChunk([]byte(line))
			if !drop || out != nil {
				t.Fatalf("line %q: drop = %v, out = %q; want drop with nil out", line, drop, out)
			}
		}
	})
}

// TestSanitizeChunkBranchTable pins the branch-level edges of chunk
// sanitization: a non-string reasoning_content is dropped (only strings
// pass through), a fractional created is truncated to its integer part,
// and a choice carrying an empty delta is KEPT (the choice exists, so the
// chunk is not dropped).
func TestSanitizeChunkBranchTable(t *testing.T) {
	t.Run("non-string reasoning_content dropped", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"choices":[{"delta":{"content":"x","reasoning_content":123}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		delta := got["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if _, ok := delta["reasoning_content"]; ok {
			t.Errorf("non-string reasoning_content kept: %v", delta)
		}
		if delta["content"] != "x" {
			t.Errorf("content = %v, want x", delta["content"])
		}
	})

	t.Run("fractional created truncated", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"created":123.7,"choices":[{"delta":{"content":"x"}}]}`))
		if drop {
			t.Fatal("chunk dropped")
		}
		got := decode(t, out)
		if got["created"] != float64(123) {
			t.Errorf("created = %v, want 123 (truncated, not rounded)", got["created"])
		}
	})

	t.Run("empty delta choice kept", func(t *testing.T) {
		out, drop := SanitizeChunk([]byte(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`))
		if drop {
			t.Fatal("choice with an empty delta must be kept")
		}
		got := decode(t, out)
		choice := got["choices"].([]any)[0].(map[string]any)
		if choice["finish_reason"] != "stop" {
			t.Errorf("finish_reason = %v, want stop", choice["finish_reason"])
		}
		if d := choice["delta"].(map[string]any); len(d) != 0 {
			t.Errorf("delta = %v, want empty", d)
		}
	})
}

// TestSanitizeChunkFastPath pins the zero-allocation fast path: a chunk that
// already satisfies every sanitize invariant is relayed verbatim (the
// returned bytes alias the input payload — no re-encode), while a chunk
// needing defaults still takes the full sanitize path.
func TestSanitizeChunkFastPath(t *testing.T) {
	payload := `{"id":"c1","object":"chat.completion.chunk","created":5,"model":"m","system_fingerprint":"fp","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":null,"logprobs":{"a":1}}]}`
	line := []byte("data: " + payload)

	out, drop := SanitizeChunk(line)
	if drop || out == nil {
		t.Fatal("canonical chunk dropped")
		return
	}
	// The fast path emits the raw payload byte-for-byte (skipping the
	// sanitize-map + marshal round trip).
	if string(out) != payload {
		t.Fatalf("fast path did not return the raw payload:\n got: %s\nwant: %s", out, payload)
	}
	got := decode(t, out)
	if got["id"] != "c1" || got["object"] != "chat.completion.chunk" || got["created"] != float64(5) || got["model"] != "m" {
		t.Fatalf("passthrough fields mangled: %v", got)
	}
	choice := got["choices"].([]any)[0].(map[string]any)
	if choice["index"] != float64(0) || choice["finish_reason"] != nil || choice["logprobs"] == nil {
		t.Fatalf("choice fields mangled: %v", choice)
		return
	}

	// A chunk needing defaults still takes the sanitize path.
	out, drop = SanitizeChunk([]byte(`data: {"choices":[{"delta":{"content":"hi"}}]}`))
	if drop || out == nil {
		t.Fatal("chunk dropped")
		return
	}
	got = decode(t, out)
	if id, _ := got["id"].(string); !strings.HasPrefix(id, "chatcmpl-") {
		t.Fatalf("id = %v, want chatcmpl- prefix (sanitize path ran)", got["id"])
	}

	// A number that saturates int64 (1e20) is integral but does not
	// round-trip through numInt64: it must take the sanitize path (the exact
	// saturated output is platform-dependent) rather than the fast path
	// relaying the raw 1e20.
	out, drop = SanitizeChunk([]byte(`{"id":"c1","object":"chat.completion.chunk","created":1e20,"model":"m","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":null}]}`))
	if drop || out == nil {
		t.Fatal("chunk dropped")
		return
	}
	got = decode(t, out)
	if c, ok := got["created"].(float64); !ok || c == 1e20 {
		t.Errorf("created = %v, want sanitize-path output (fast path must not relay 1e20)", got["created"])
	}
}

// TestSanitizeChunkMapped pins the single-decode contract the streaming
// relays rely on: clean is byte-identical to SanitizeChunkOpts, and chunk
// is the decoded chunk clean encodes (semantically identical, byte-identical
// on the sanitize path), on both the fast and the sanitize path. A caller
// can therefore rewrite chunk instead of re-decoding clean.
func TestSanitizeChunkMapped(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		wantRaw bool // fast path: clean aliases the raw payload, may differ byte-wise from a re-marshal
	}{
		{"fast path", `data: {"id":"c1","object":"chat.completion.chunk","created":5,"model":"m","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":null}]}`, true},
		{"sanitize path", `data: {"choices":[{"delta":{"content":"hi"}}]}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantClean, wantDrop := SanitizeChunkOpts([]byte(tc.line), DefaultOptions())
			clean, chunk, drop := SanitizeChunkMapped([]byte(tc.line), DefaultOptions())
			if drop != wantDrop {
				t.Fatalf("drop = %v, want %v", drop, wantDrop)
			}
			if chunk == nil {
				t.Fatal("chunk = nil, want decoded map")
			}
			if got := decode(t, clean); !reflect.DeepEqual(got, chunk) {
				t.Fatalf("chunk = %#v, want the decoded clean map %#v", chunk, got)
			}
			if tc.wantRaw {
				raw := strings.TrimPrefix(tc.line, "data: ")
				if string(clean) != raw {
					t.Fatalf("fast path clean = %q, want raw payload %q", clean, raw)
				}
				// The fast path must return exactly what SanitizeChunkOpts
				// returns (both alias the raw payload).
				if string(clean) != string(wantClean) {
					t.Fatalf("fast path clean = %q, want SanitizeChunkOpts output %q", clean, wantClean)
				}
				return
			}
			// Sanitize path: the sanitize step must actually have run
			// (defaults present) and the map stays JSON-decode-equivalent.
			if id, _ := chunk["id"].(string); !strings.HasPrefix(id, "chatcmpl-") {
				t.Fatalf("sanitize path id = %q, want chatcmpl- default", chunk["id"])
			}
			if chunk["object"] != "chat.completion.chunk" {
				t.Fatalf("object = %v, want chat.completion.chunk", chunk["object"])
			}
			if _, ok := chunk["created"].(float64); !ok {
				t.Fatalf("created = %#v, want float64 (JSON number semantics preserved)", chunk["created"])
			}
		})
	}

	if clean, chunk, drop := SanitizeChunkMapped([]byte("{bad"), DefaultOptions()); !drop || clean != nil || chunk != nil {
		t.Fatalf("malformed line: clean=%q chunk=%v drop=%v; want drop with nils", clean, chunk, drop)
	}
}

// TestSanitizeChunkEnrichmentKeys pins the optional top-level enrichment
// keys (service_tier / obfuscation / moderation) passing through the
// sanitizer instead of being dropped as unknown keys, while genuinely
// unknown keys (e.g. a dialect-only field) stay dropped.
func TestSanitizeChunkEnrichmentKeys(t *testing.T) {
	in := `{"id":"chatcmpl-a","object":"chat.completion.chunk","created":1,"model":"m","service_tier":"default","obfuscation":"abc","moderation":{"id":"modr_1","status":"flagged"},"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}],"usage":null}`
	out, drop := SanitizeChunk([]byte(in))
	if drop {
		t.Fatal("chunk dropped")
	}
	var chunk map[string]any
	if err := json.Unmarshal(out, &chunk); err != nil {
		t.Fatalf("output not JSON: %v: %s", err, out)
	}
	if chunk["service_tier"] != "default" {
		t.Errorf("service_tier = %v, want 'default'", chunk["service_tier"])
	}
	if chunk["obfuscation"] != "abc" {
		t.Errorf("obfuscation = %v, want 'abc'", chunk["obfuscation"])
	}
	mod, _ := chunk["moderation"].(map[string]any)
	if mod == nil || mod["id"] != "modr_1" {
		t.Errorf("moderation = %v, want {id: modr_1}", chunk["moderation"])
	}
	if chunk["usage"] != nil {
		t.Errorf("null usage must be dropped, got %v", chunk["usage"])
	}

	// Unknown keys stay dropped.
	in2 := `{"id":"chatcmpl-b","object":"chat.completion.chunk","created":1,"model":"m","dialect_only":true,"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`
	out2, drop2 := SanitizeChunk([]byte(in2))
	if drop2 {
		t.Fatal("chunk dropped")
	}
	if strings.Contains(string(out2), "dialect_only") {
		t.Errorf("unknown top-level key leaked: %s", out2)
	}
}

// TestSanitizeChunkEnrichmentKeysFastPath pins the zero-allocation path:
// a chunk that satisfies every invariant (including the enrichment keys)
// is relayed verbatim.
func TestSanitizeChunkEnrichmentKeysFastPath(t *testing.T) {
	in := []byte(`{"id":"chatcmpl-f","object":"chat.completion.chunk","created":1,"model":"m","service_tier":"default","choices":[{"index":0,"delta":{"content":"hi","role":"assistant"},"finish_reason":null}]}`)
	out, drop := SanitizeChunk(in)
	if drop {
		t.Fatal("chunk dropped")
	}
	if string(out) != string(in) {
		t.Errorf("fast path re-encoded: %s", out)
	}
}
