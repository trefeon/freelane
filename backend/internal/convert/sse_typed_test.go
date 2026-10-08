package convert

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestTryFastChunkMatchesMapPath pins the typed fast-path equivalence
// contract: whenever TryFastChunk accepts a chunk (no drop, no fallback),
// its Clean bytes are byte-identical to what SanitizeChunkMapped returns
// for the same line. Any mirror bug (a case the map path would rebuild)
// fails here instead of corrupting a stream. Lines the fast path declines
// only assert drop parity — the map path owns their output.
func TestTryFastChunkMatchesMapPath(t *testing.T) {
	fastLines := []string{
		// Plain text delta.
		`data: {"id":"chatcmpl-b","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"tok1"},"finish_reason":null}]}`,
		// Role + content on a later chunk.
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}],"system_fingerprint":"fp_1"}`,
		// Terminal text chunk (finish stop, empty delta).
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		// Terminal tool_calls chunk without the key (fragments came earlier).
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		// Both reasoning twins present as strings.
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"reasoning_content":"r","reasoning":"r"},"finish_reason":null}]}`,
		// Thinking-only delta.
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"thinking":"hmm"},"finish_reason":null}]}`,
		// Non-string content (multimodal array) passes through verbatim.
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"content":[{"type":"text","text":"hi"}]},"finish_reason":null}]}`,
		// Unknown delta keys pass through verbatim.
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"content":"hi","custom_key":1},"finish_reason":null}]}`,
		// Enrichment keys (incl. nulls, matching the map fast path).
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}],"service_tier":"flex","obfuscation":null}`,
		// Code content with < and fences but no candidate opener.
		`data: {"id":"x","object":"chat.completion.chunk","created":1730000000,"model":"m","choices":[{"index":0,"delta":{"content":"if (a < b) {` + "\\n```go\\nx := 1\\n```\\n" + `}"},"finish_reason":null}]}`,
	}
	fallbackLines := []string{
		// tool_calls / usage markers route to the map path.
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"bash","arguments":"{}"}}]},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`,
		// Error chunks are rebuilt.
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"error":{"message":"bad","type":"upstream_error"}}`,
		// Shape abnormalities the map path normalizes.
		`data: {"object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"x","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":0,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null,"logprobs":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":null},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":null,"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0.5,"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}],"unknown_key":1}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null,"mystery":2}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"reasoning_content":"r"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"reasoning_content":5},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"reasoning_content":null},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}],"system_fingerprint":""}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null},{"index":1,"delta":{"content":"yo"},"finish_reason":null}]}`,
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]} trailing`,
		`data: {"id":7,"object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
	}
	for _, line := range fastLines {
		wantClean, _, wantDrop := SanitizeChunkMapped([]byte(line), DefaultOptions())
		fc, drop, fallback := TryFastChunk([]byte(line), "")
		if drop != wantDrop {
			t.Errorf("fast line drop = %v, want %v: %s", drop, wantDrop, line)
			continue
		}
		if fallback {
			t.Errorf("fast line took fallback, want fast path: %s", line)
			continue
		}
		if !drop && string(fc.Clean) != string(wantClean) {
			t.Errorf("fast clean = %q, want %q: %s", fc.Clean, wantClean, line)
		}
	}
	for _, line := range fallbackLines {
		_, _, wantDrop := SanitizeChunkMapped([]byte(line), DefaultOptions())
		_, drop, fallback := TryFastChunk([]byte(line), "")
		if drop && !wantDrop {
			t.Errorf("fallback line drop = %v, want %v: %s", drop, wantDrop, line)
			continue
		}
		// Under-drop is safe by construction (the relay's map path
		// decides): malformed lines the map drops but the fast path
		// declines still drop downstream. Only a fast ACCEPT must
		// match the map output — asserted by the fastLines loop.
		if !drop && !fallback {
			t.Errorf("line took fast path, want fallback: %s", line)
		}
	}
	// Drop parity for non-chunk lines (well-formed enough to decide).
	for _, line := range []string{"", ": comment", "event: ping", "data: "} {
		_, _, wantDrop := SanitizeChunkMapped([]byte(line), DefaultOptions())
		_, drop, _ := TryFastChunk([]byte(line), "")
		if drop != wantDrop {
			t.Errorf("junk line %q drop = %v, want %v", line, drop, wantDrop)
		}
	}
	// Reasoning fold mode declines reasoning chunks to the map path.
	rcLine := `data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"reasoning_content":"r","reasoning":"r"},"finish_reason":null}]}`
	if _, _, fallback := TryFastChunk([]byte(rcLine), "think"); !fallback {
		t.Error("reasoning chunk with fold mode took fast path, want fallback")
	}
	if _, _, fallback := TryFastChunk([]byte(rcLine), ""); fallback {
		t.Error("reasoning twins without fold mode took fallback, want fast path")
	}
}

// TestTryFastChunkValidatorShapes pins the key validator: spacing,
// nesting, case variants, duplicates, and structural edges must agree
// with the map path (fast-accept ⟹ byte-identical output).
func TestTryFastChunkValidatorShapes(t *testing.T) {
	lines := []string{
		// Spaced keys stay fast (validator is spacing-aware).
		`data: {"id" : "x" , "object" : "chat.completion.chunk" , "created" : 1 , "model" : "m" , "choices" : [{"index" : 0 , "delta" : {"content" : "hi"} , "finish_reason" : null}]}`,
		// Nested unknown keys inside known containers pass (values skip).
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","moderation":{"weird":[1,{"deep":"y"}]},"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		// Duplicate keys last-wins like encoding/json.
		`data: {"id":"x","id":"y","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		// Empty choices array drops (no usage).
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[]}`,
		// Empty object drops.
		`data: {}`,
		// Case-variant key falls back (map normalizes it away).
		`data: {"ID":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		// Non-object choice element falls back.
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":["nope"]}`,
		// Null choice element falls back.
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[null]}`,
		// Key-like text inside strings never confuses the validator.
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"{\"a\":1, \"unknown\": 2}"},"finish_reason":null}]}`,
		// Escaped chars in strings skip correctly.
		`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"a\"b\\c"},"finish_reason":null}]}`,
	}
	for _, line := range lines {
		wantClean, _, wantDrop := SanitizeChunkMapped([]byte(line), DefaultOptions())
		fc, drop, fallback := TryFastChunk([]byte(line), "")
		if drop && !wantDrop {
			t.Errorf("validator line over-drops: %s", line)
			continue
		}
		if !drop && !fallback && (wantDrop || string(fc.Clean) != string(wantClean)) {
			t.Errorf("validator line fast-accept diverges (wantDrop=%v): %s", wantDrop, line)
		}
	}
}

// TestFeedXMLContentParity pins that the shared feed matches the old
// map-path feed semantics: identity for plain text (with the extractor
// left idle), scrub+append for candidate blocks.
func TestFeedXMLContentParity(t *testing.T) {
	var x XMLToolCallExtractor
	idx := 0
	// Plain text: identity, extractor stays idle.
	text, merged, changed, appended := FeedXMLContent(&x, &idx, nil, "plain prose, no tags")
	if text != "plain prose, no tags" || merged != nil || changed || appended || !x.IsIdle() {
		t.Fatalf("plain feed = (%q, %v, %v, %v), want identity", text, merged, changed, appended)
	}
	// Code with angle brackets but no opener: identity.
	code := "if (a < b) { return vec<T>::new(); }"
	text, _, changed, appended = FeedXMLContent(&x, &idx, nil, code)
	if text != code || changed || appended || !x.IsIdle() {
		t.Fatalf("code feed changed identity: (%q, %v, %v)", text, changed, appended)
	}
	// Fenced code block (non-tool tag): identity — fences alone never open.
	fenced := "here:\n```go\nx := 1\n```\ndone"
	text, _, changed, appended = FeedXMLContent(&x, &idx, nil, fenced)
	if text != fenced || changed || appended || !x.IsIdle() {
		t.Fatalf("fence feed changed identity: (%q, %v, %v)", text, changed, appended)
	}
	// Open block: text withheld, extractor buffered.
	text, _, changed, _ = FeedXMLContent(&x, &idx, nil, "run <tool_call>{\"name\":\"bash\",\"arguments\":\"{}\"} trailing")
	if !changed || text != "run " {
		t.Fatalf("open block feed = (%q, %v), want withheld", text, changed)
	}
	if x.IsIdle() {
		t.Fatal("extractor idle after open block, want buffered state")
	}
	// Complete block in one fragment closes and appends a native fragment.
	var y XMLToolCallExtractor
	idx2 := 0
	text2, merged2, _, appended2 := FeedXMLContent(&y, &idx2, nil, "run <tool_call>{\"name\":\"bash\",\"arguments\":\"{}\"}</tool_call> done")
	if !strings.Contains(text2, "run ") || !strings.Contains(text2, " done") || !appended2 || len(merged2) != 1 {
		t.Fatalf("closed block feed = (%q, %d frags, %v), want text + 1 frag", text2, len(merged2), appended2)
	}
	frag, _ := merged2[0].(map[string]any)
	fn, _ := frag["function"].(map[string]any)
	if name, _ := fn["name"].(string); name != "bash" {
		t.Fatalf("fragment name = %q, want bash", name)
	}
}

// TestUnquoteJSONStringParity fuzzes the hand-rolled string decoder against
// encoding/json: identical accept/reject and identical output on every
// tricky input (escapes, surrogates, controls, truncation).
func TestUnquoteJSONStringParity(t *testing.T) {
	inputs := []string{
		`""`, `"a"`, `"hello world"`, `"tab\there"`, `"nl\nhere"`,
		`"quote\"here"`, `"back\\slash"`, `"slash\/here"`,
		`"cr\rhere"`, `"ff\fhere"`, `"bs\bhere"`,
		`"uni\u00e9here"`, `"cap\u00C9here"`, `"sur\ud83d\ude00here"`,
		`"lone high\ud800here"`, `"lone low\udc00here"`,
		`"bad high\ud800\u1234here"`, `"trunc\ud80"`, `"badhex\uxyzw"`,
		`"badesc\qhere"`, `"unterminated`,
		"\"control\x01here\"", "\"del\x7fhere\"",
		`"emoji here"`, `"\u0000"`, `"\u001f"`,
		`"a"`, `"\ud7ff\ue000"`, `"\uffff"`,
		`5`, `true`, `[]`, `{}`, ``, `"`,
	}
	for _, in := range inputs {
		var want string
		wantErr := json.Unmarshal([]byte(in), &want) != nil
		got, ok := unquoteJSONString([]byte(in))
		if (ok && !wantErr) || (!ok && wantErr) {
			// Both agree on validity; check value equality on success.
			if ok && got != want {
				t.Errorf("unquote(%q) = %q, want %q", in, got, want)
			}
			continue
		}
		t.Errorf("unquote(%q) ok = %v, want parity with encoding/json err = %v", in, ok, wantErr)
	}
}

// TestScanDeltaObjectParity drives the delta scanner against map decoding
// across shapes: known fields extract last-wins, unknown keys skip,
// tool_calls fails, malformed shapes fail.
func TestScanDeltaObjectParity(t *testing.T) {
	cases := []struct {
		delta   string
		wantErr bool
		content string
	}{
		{`{"content":"hi"}`, false, "hi"},
		{`{"content":"a","content":"b"}`, false, "b"},
		{`{}`, false, ""},
		{`{"unknown":1,"content":"x","other":{"nested":true}}`, false, "x"},
		{`{"content":null}`, false, ""},
		{`{"content":["a"]}`, false, ""},
		{`{"reasoning_content":"r","reasoning":"r2","thinking":"t"}`, false, ""},
		{`{"tool_calls":[]}`, true, ""},
		{`{"content":"x", "tool_calls" : []}`, true, ""},
		{`{"content":"esc \"q\" ok"}`, false, "esc \"q\" ok"},
		{`{"content":"uni \u00e9"}`, false, "uni é"},
		{`{"a":1,}`, true, ""},
		{`{"a":1`, true, ""},
		{`[1,2]`, true, ""},
		{`null`, false, ""},
		{`{"content":"x"`, true, ""},
		{`{"content":"a\"b"}`, false, "a\"b"},
	}
	for _, tc := range cases {
		var d StreamDelta
		err := d.UnmarshalJSON([]byte(tc.delta))
		if tc.wantErr != (err != nil) {
			t.Errorf("scan(%s) err = %v, wantErr %v", tc.delta, err, tc.wantErr)
			continue
		}
		if err != nil {
			continue
		}
		// Cross-check extracted content against map decoding.
		var m map[string]any
		if jerr := json.Unmarshal([]byte(tc.delta), &m); jerr != nil {
			t.Errorf("scan(%s) accepted invalid JSON", tc.delta)
			continue
		}
		wantContent, _ := m["content"].(string)
		if tc.content != "" && d.Content.str != tc.content {
			t.Errorf("scan(%s) content = %q, want %q", tc.delta, d.Content.str, tc.content)
		}
		if wantContent != "" && d.Content.str != wantContent {
			t.Errorf("scan(%s) content = %q, map says %q", tc.delta, d.Content.str, wantContent)
		}
	}
}
