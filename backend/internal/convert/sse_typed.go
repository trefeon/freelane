package convert

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// ---------------------------------------------------------------------------
// Typed streaming fast path (Phase 2): zero-map decode for text chunks.
// ---------------------------------------------------------------------------
//
// Every streamed chunk used to decode into map[string]any (~36 heap objects:
// nested maps for choices/delta, slice headers, boxed interface values),
// only for the rewrite pipeline to discover that 90%+ of chunks need no
// mutation and return the raw bytes. This path decodes into StreamChunk
// (~13 allocs, all scalars) and proves the map decode unnecessary. Any
// doubt falls back to the map path — a false fallback costs microseconds,
// a false fast-path would corrupt the stream.
//
// Equivalence contract (mirrors needsSanitize + sanitizeChunk exactly):
//   - tool_calls or usage anywhere in the line → map path (pre-scanned on
//     raw bytes, so tool-argument fragments never pay a wasted struct
//     decode on top of the map decode they need).
//   - unknown top-level or choice-level keys → map path (they are dropped
//     there; DisallowUnknownFields detects them). Unknown DELTA keys pass
//     through verbatim in both paths, so the delta struct stays lenient.
//   - error present (even null), usage present, id/object/created/model
//     missing or abnormal, choices != 1, finish_reason missing,
//     null logprobs, null content, exactly-one-of reasoning twins,
//     non-string reasoning, empty fingerprint → map path.
//   - non-string content (arrays for multimodal) passes through verbatim
//     in both paths: no XML feed, no capture.
//   - reasoning fold mode (reasoningInContent != "") with reasoning
//     present → map path (the fold mutates).

// fastPathBypassMarkers route a chunk straight to the map path on raw bytes:
// tool_calls (the rewrite pipeline needs the full map: restore, reshape,
// end_turn tracking) and usage (the spend ledger needs the map form). The
// trailing colon keys on the KEY form: a finish_reason VALUE of "tool_calls"
// (every native tool-call terminal chunk) must stay on the fast path. A
// value containing the key form (JSON code samples) only costs a fallback,
// never correctness.
var fastPathBypassMarkers = [][]byte{[]byte(`"tool_calls":`), []byte(`"usage":`)}

// errDeltaToolCalls marks a delta carrying a tool_calls key: the chunk
// needs the map pipeline. Any decode error also falls back, so the
// sentinel never needs distinguishing — it only names the cause.
var errDeltaToolCalls = errors.New("convert: delta carries tool_calls")

// optString is a JSON value that remembers its shape without copying the
// raw bytes: present tracks the key, null an explicit null, isStr/str a
// decoded string. Only actually-present strings allocate (the copy the
// caller needs); nulls and non-strings cost nothing. It exists because a
// missing key and an explicit null decode identically into pointers, but
// the map path treats them differently (missing content is fine, null
// content is deleted).
type optString struct {
	present bool
	null    bool
	isStr   bool
	str     string
}

// UnmarshalJSON records the value shape; the Decoder hands it the raw
// value subslice, so nothing copies except a needed string.
func (o *optString) UnmarshalJSON(data []byte) error {
	o.present = true
	if string(data) == "null" {
		o.null = true
		return nil
	}
	if len(data) >= 2 && data[0] == '"' {
		s, ok := unquoteJSONString(data)
		if !ok {
			return errBadJSONString
		}
		o.isStr, o.str = true, s
	}
	// Numbers, bools, arrays, objects: present but non-string — the map
	// path passes them through verbatim, so the value is irrelevant.
	return nil
}

// optInt is a JSON integer that remembers presence; non-integers (floats,
// strings, exponents) error so the chunk falls back to the map path,
// which truncates or normalizes them.
type optInt struct {
	present bool
	v       int
}

// UnmarshalJSON decodes the integer value inline (no indirection alloc).
func (o *optInt) UnmarshalJSON(data []byte) error {
	o.present = true
	v, ok := parseNonNegativeInt(data)
	if !ok {
		return errBadJSONInt
	}
	o.v = v
	return nil
}

// keySeen records bare key presence for values the fast path ignores
// (usage/error are map-path-only; enrichment keys ride verbatim): any
// value shape flips the flag with zero allocation.
type keySeen bool

// UnmarshalJSON marks the key present without touching the value.
func (k *keySeen) UnmarshalJSON([]byte) error {
	*k = true
	return nil
}

// StreamDelta is the typed view of one choice delta on the fast path.
// Decoded through a custom unmarshaler (below) so unknown keys stay
// lenient — ignored here while the returned raw bytes preserve them,
// matching sanitizeChunk's wholesale delta copy — while the outer
// Decoder's DisallowUnknownFields stays strict everywhere else.
type StreamDelta struct {
	present          bool
	isNull           bool
	Content          optString `json:"content"`
	ReasoningContent optString `json:"reasoning_content"`
	Reasoning        optString `json:"reasoning"`
	Thinking         optString `json:"thinking"`
}

// UnmarshalJSON decodes the delta in a single scan (see scanDeltaObject):
// every top-level member visited once, known strings extracted in place,
// any tool_calls key failing to the map pipeline. No nested Unmarshal
// pass, no RawMessage copies.
func (d *StreamDelta) UnmarshalJSON(data []byte) error {
	d.present = true
	if string(data) == "null" {
		d.isNull = true
		return nil
	}
	return scanDeltaObject(data, d)
}

// isNullFlag records whether a value is explicitly JSON null (used where
// only the null-vs-rest distinction matters, e.g. logprobs).
type isNullFlag bool

// UnmarshalJSON sets the flag for an explicit null, clears otherwise.
func (b *isNullFlag) UnmarshalJSON(data []byte) error {
	*b = isNullFlag(string(data) == "null")
	return nil
}

// fpCheck validates the system fingerprint without copying it: present
// tracks the key, ok a non-empty string value (empty/non-string values
// are dropped downstream, so they need the map path).
type fpCheck struct {
	present bool
	ok      bool
}

// UnmarshalJSON checks shape only: a quoted value longer than "" passes.
func (f *fpCheck) UnmarshalJSON(data []byte) error {
	f.present = true
	f.ok = len(data) > 2 && data[0] == '"'
	return nil
}

// errBadJSONString marks a malformed JSON string value; errBadJSONInt a
// malformed integer. Both fail safe to the map path.
var (
	errBadJSONString = errors.New("convert: malformed JSON string")
	errBadJSONInt    = errors.New("convert: malformed JSON integer")
)

// unquoteJSONString decodes a JSON string literal (including quotes) into
// a Go string, exactly like encoding/json: all two-byte escapes plus
// \uXXXX with surrogate-pair combining (unpaired surrogates become U+FFFD),
// and an error for unescaped controls, bad escapes, or non-strings. Only
// valid strings copy; anything else costs nothing.
func unquoteJSONString(data []byte) (string, bool) {
	if len(data) < 2 || data[0] != '"' || data[len(data)-1] != '"' {
		return "", false
	}
	inner := data[1 : len(data)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		// No escapes: still validate (unescaped controls are invalid).
		for _, c := range inner {
			if c < 0x20 {
				return "", false
			}
		}
		return string(inner), true
	}
	var buf []byte
	for i := 0; i < len(inner); {
		c := inner[i]
		if c != '\\' {
			if c < 0x20 {
				return "", false
			}
			buf = append(buf, c)
			i++
			continue
		}
		i++
		if i >= len(inner) {
			return "", false
		}
		switch e := inner[i]; e {
		case '"', '\\', '/':
			buf = append(buf, e)
		case 'b':
			buf = append(buf, '\b')
		case 'f':
			buf = append(buf, '\f')
		case 'n':
			buf = append(buf, '\n')
		case 'r':
			buf = append(buf, '\r')
		case 't':
			buf = append(buf, '\t')
		case 'u':
			r, size := decodeUTF16Escape(inner[i+1:])
			if size < 0 {
				return "", false
			}
			var rb [4]byte
			n := encodeRune(rb[:], r)
			buf = append(buf, rb[:n]...)
			i += size
		default:
			return "", false
		}
		i++
	}
	return string(buf), true
}

// decodeUTF16Escape decodes the hex digits after \u (s is the bytes after
// the 'u'): a lone unit (with surrogate-pair combining, unpaired →
// U+FFFD, mirroring encoding/json). Returns the rune and the bytes
// consumed past 'u', or size < 0 on malformed input.
func decodeUTF16Escape(s []byte) (rune, int) {
	v, ok := parseHex4(s)
	if !ok {
		return 0, -1
	}
	r := rune(v)
	consumed := 4
	if r >= 0xD800 && r <= 0xDBFF && len(s) >= 10 && s[4] == '\\' && s[5] == 'u' {
		// High surrogate: probe the raw low unit (no substitution —
		// the probe must see the real value to decide combining).
		if lo, ok := parseHex4(s[6:]); ok && lo >= 0xDC00 && lo <= 0xDFFF {
			r = 0x10000 + (r-0xD800)<<10 + (lo - 0xDC00)
			consumed = 10
		} else {
			r = 0xFFFD
		}
	} else if r >= 0xD800 && r <= 0xDFFF {
		r = 0xFFFD
	}
	return r, consumed
}

// parseHex4 parses 4 hex digits (the payload of a \u escape) with no
// surrogate handling: substitution decisions belong to the caller, so a
// pairing probe never destroys the value it inspects.
func parseHex4(s []byte) (rune, bool) {
	if len(s) < 4 {
		return 0, false
	}
	v := 0
	for i := 0; i < 4; i++ {
		c := s[i]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		default:
			return 0, false
		}
		v = v*16 + d
	}
	return rune(v), true
}

// encodeRune encodes r as UTF-8 into buf (which must fit 4 bytes),
// returning the length. Tiny local copy so this file stays stdlib-only.
func encodeRune(buf []byte, r rune) int {
	if r < 0x80 {
		buf[0] = byte(r)
		return 1
	}
	if r < 0x800 {
		buf[0] = 0xC0 | byte(r>>6)
		buf[1] = 0x80 | byte(r&0x3F)
		return 2
	}
	if r < 0x10000 {
		buf[0] = 0xE0 | byte(r>>12)
		buf[1] = 0x80 | byte(r>>6&0x3F)
		buf[2] = 0x80 | byte(r&0x3F)
		return 3
	}
	buf[0] = 0xF0 | byte(r>>18)
	buf[1] = 0x80 | byte(r>>12&0x3F)
	buf[2] = 0x80 | byte(r>>6&0x3F)
	buf[3] = 0x80 | byte(r&0x3F)
	return 4
}

// parseNonNegativeInt parses ASCII digits with overflow check (upstream
// indexes are 0-based; anything else fails safe to the map path).
func parseNonNegativeInt(data []byte) (int, bool) {
	if len(data) == 0 {
		return 0, false
	}
	v := 0
	for _, c := range data {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := int(c - '0')
		if v > (1<<31-1-d)/10 {
			return 0, false
		}
		v = v*10 + d
	}
	return v, true
}

// Known chunk/choice keys for the validator (package vars so membership
// compares never allocate).
var (
	topKeyID                = []byte(`"id"`)
	topKeyObject            = []byte(`"object"`)
	topKeyCreated           = []byte(`"created"`)
	topKeyModel             = []byte(`"model"`)
	topKeyChoices           = []byte(`"choices"`)
	topKeyUsage             = []byte(`"usage"`)
	topKeyError             = []byte(`"error"`)
	topKeySystemFingerprint = []byte(`"system_fingerprint"`)
	topKeyServiceTier       = []byte(`"service_tier"`)
	topKeyObfuscation       = []byte(`"obfuscation"`)
	topKeyModeration        = []byte(`"moderation"`)
	choiceKeyIndex          = []byte(`"index"`)
	choiceKeyDelta          = []byte(`"delta"`)
	choiceKeyFinishReason   = []byte(`"finish_reason"`)
	choiceKeyLogprobs       = []byte(`"logprobs"`)
)

// validateChunkKeys reports whether every top-level and choice-level key
// belongs to the known sets (unknown keys are dropped downstream, so they
// need the map path). Delta-level keys stay unchecked — unknown delta keys
// pass through verbatim in both paths. Zero allocation: keys compare
// byte-exact (the producer emits simple keys unescaped) and values skip
// by span. Lets the outer decode use pooled Unmarshal instead of a
// per-chunk strict Decoder (whose refill/read buffer dominates the
// fast-path profile).
func validateChunkKeys(data []byte) bool {
	pos := skipWsBytes(data, 0)
	if pos >= len(data) || data[pos] != '{' {
		return false
	}
	pos++
	pos = skipWsBytes(data, pos)
	if pos < len(data) && data[pos] == '}' {
		return true // empty object (no choices → dropped downstream)
	}
	for {
		pos = skipWsBytes(data, pos)
		key, next, ok := scanJSONString(data, pos)
		if !ok || !isKnownTopKey(key) {
			return false
		}
		pos = next
		pos = skipWsBytes(data, pos)
		if pos >= len(data) || data[pos] != ':' {
			return false
		}
		pos = skipWsBytes(data, pos+1)
		if pos >= len(data) {
			return false
		}
		if bytes.Equal(key, topKeyChoices) {
			var ok bool
			if pos, ok = validateChoicesArray(data, pos); !ok {
				return false
			}
		} else if nextPos, ok := skipJSONValue(data, pos); ok {
			pos = nextPos
		} else {
			return false
		}
		pos = skipWsBytes(data, pos)
		if pos >= len(data) {
			return false
		}
		if data[pos] == ',' {
			pos++
			continue
		}
		return data[pos] == '}'
	}
}

// validateChoicesArray validates every element object of the choices array
// at pos (which must be '['), returning the position past ']'. Non-object
// elements fail (the map path normalizes them).
func validateChoicesArray(data []byte, pos int) (int, bool) {
	if pos >= len(data) || data[pos] != '[' {
		return pos, false
	}
	pos = skipWsBytes(data, pos+1)
	if pos < len(data) && data[pos] == ']' {
		return pos + 1, true
	}
	for {
		pos = skipWsBytes(data, pos)
		if pos >= len(data) || data[pos] != '{' {
			return pos, false
		}
		var ok bool
		if pos, ok = validateChoiceObject(data, pos); !ok {
			return pos, false
		}
		pos = skipWsBytes(data, pos)
		if pos >= len(data) {
			return pos, false
		}
		if data[pos] == ',' {
			pos++
			continue
		}
		if data[pos] == ']' {
			return pos + 1, true
		}
		return pos, false
	}
}

// validateChoiceObject validates one choice object's member keys,
// returning the position past '}'.
func validateChoiceObject(data []byte, pos int) (int, bool) {
	pos++ // consume '{'
	pos = skipWsBytes(data, pos)
	if pos < len(data) && data[pos] == '}' {
		return pos + 1, true
	}
	for {
		pos = skipWsBytes(data, pos)
		key, next, ok := scanJSONString(data, pos)
		if !ok || !isKnownChoiceKey(key) {
			return pos, false
		}
		pos = skipWsBytes(data, next)
		if pos >= len(data) || data[pos] != ':' {
			return pos, false
		}
		var ok2 bool
		if pos, ok2 = skipJSONValue(data, skipWsBytes(data, pos+1)); !ok2 {
			return pos, false
		}
		pos = skipWsBytes(data, pos)
		if pos >= len(data) {
			return pos, false
		}
		if data[pos] == ',' {
			pos++
			continue
		}
		if data[pos] == '}' {
			return pos + 1, true
		}
		return pos, false
	}
}

// skipWsBytes skips JSON whitespace from pos.
func skipWsBytes(data []byte, pos int) int {
	for pos < len(data) && (data[pos] == ' ' || data[pos] == '\t' || data[pos] == '\r' || data[pos] == '\n') {
		pos++
	}
	return pos
}

// isKnownTopKey reports whether key (quoted) is a known chunk key.
// Length-switched so most misses exit on the length compare alone.
func isKnownTopKey(key []byte) bool {
	switch len(key) {
	case 4:
		return bytes.Equal(key, topKeyID)
	case 7:
		return bytes.Equal(key, topKeyModel) || bytes.Equal(key, topKeyUsage) || bytes.Equal(key, topKeyError)
	case 8:
		return bytes.Equal(key, topKeyObject)
	case 9:
		return bytes.Equal(key, topKeyCreated) || bytes.Equal(key, topKeyChoices)
	case 12:
		return bytes.Equal(key, topKeyModeration)
	case 13:
		return bytes.Equal(key, topKeyObfuscation)
	case 14:
		return bytes.Equal(key, topKeyServiceTier)
	case 20:
		return bytes.Equal(key, topKeySystemFingerprint)
	}
	return false
}

// isKnownChoiceKey reports whether key (quoted) is a known choice key.
func isKnownChoiceKey(key []byte) bool {
	switch len(key) {
	case 7:
		return bytes.Equal(key, choiceKeyIndex) || bytes.Equal(key, choiceKeyDelta)
	case 10:
		return bytes.Equal(key, choiceKeyLogprobs)
	case 15:
		return bytes.Equal(key, choiceKeyFinishReason)
	}
	return false
}

// scanDeltaObject walks one delta object's top-level members, extracting
// the four known string fields last-wins (matching encoding/json) and
// failing on any tool_calls key. Unknown keys skip by. Any structural
// surprise errors to the map path — never a mis-read.
func scanDeltaObject(data []byte, d *StreamDelta) error {
	if len(data) == 0 || data[0] != '{' {
		return errBadDeltaShape
	}
	pos := 1
	skipWS := func() {
		for pos < len(data) && (data[pos] == ' ' || data[pos] == '\t' || data[pos] == '\r' || data[pos] == '\n') {
			pos++
		}
	}
	skipWS()
	if pos < len(data) && data[pos] == '}' {
		return nil // empty delta
	}
	for {
		skipWS()
		// Member key: a quoted string (byte-compared; the producer never
		// escapes simple keys, and an unparseable key fails safe).
		key, next, ok := scanJSONString(data, pos)
		if !ok {
			return errBadDeltaShape
		}
		pos = next
		skipWS()
		if pos >= len(data) || data[pos] != ':' {
			return errBadDeltaShape
		}
		pos++
		skipWS()
		if pos >= len(data) {
			return errBadDeltaShape
		}
		if string(key) == `"tool_calls"` {
			return errDeltaToolCalls
		}
		if target := deltaFieldFor(key, d); target != nil {
			val, isNull, isStr, nextPos, ok := scanJSONValue(data, pos)
			if !ok {
				return errBadDeltaShape
			}
			pos = nextPos
			if isNull {
				target.present, target.null = true, true
			} else if isStr {
				s, ok := unquoteJSONString(val)
				if !ok {
					return errBadJSONString
				}
				target.present, target.isStr, target.str = true, true, s
			} else {
				target.present = true // non-string: present, verbatim
			}
		} else if nextPos, ok := skipJSONValue(data, pos); ok {
			pos = nextPos
		} else {
			return errBadDeltaShape
		}
		skipWS()
		if pos >= len(data) {
			return errBadDeltaShape
		}
		if data[pos] == ',' {
			pos++
			continue
		}
		if data[pos] == '}' {
			return nil
		}
		return errBadDeltaShape
	}
}

// errBadDeltaShape marks a delta that is not a well-formed JSON object.
var errBadDeltaShape = errors.New("convert: malformed delta object")

// deltaFieldFor maps a raw quoted member key to its target shape memory
// (nil for unknown keys, which skip by). Keys compare byte-exact: the
// producer emits simple keys unescaped.
func deltaFieldFor(key []byte, d *StreamDelta) *optString {
	switch string(key) {
	case `"content"`:
		return &d.Content
	case `"reasoning_content"`:
		return &d.ReasoningContent
	case `"reasoning"`:
		return &d.Reasoning
	case `"thinking"`:
		return &d.Thinking
	}
	return nil
}

// scanJSONString parses one JSON string literal at pos (validating
// escapes structurally, without decoding): returns the raw literal
// (including quotes), the next position, and ok.
func scanJSONString(data []byte, pos int) (raw []byte, next int, ok bool) {
	if pos >= len(data) || data[pos] != '"' {
		return nil, pos, false
	}
	i := pos + 1
	for i < len(data) {
		c := data[i]
		if c == '"' {
			return data[pos : i+1], i + 1, true
		}
		if c == '\\' {
			i++
			if i >= len(data) {
				return nil, pos, false
			}
			// \u needs 4 hex digits; anything else is one char. The
			// value decoder re-validates; here only the span matters.
			if data[i] == 'u' {
				if i+4 >= len(data) {
					return nil, pos, false
				}
				i += 4
			}
		}
		i++
	}
	return nil, pos, false
}

// scanJSONValue classifies the value at pos: returns its raw bytes, null
// and string flags, the next position, and ok. Strings return the full
// literal for unquoting; composite values return no bytes (only the span
// end matters).
func scanJSONValue(data []byte, pos int) (val []byte, isNull, isStr bool, next int, ok bool) {
	if pos >= len(data) {
		return nil, false, false, pos, false
	}
	switch c := data[pos]; c {
	case '"':
		raw, nextPos, ok := scanJSONString(data, pos)
		if !ok {
			return nil, false, false, pos, false
		}
		return raw, false, true, nextPos, true
	case 'n':
		if len(data)-pos >= 4 && string(data[pos:pos+4]) == "null" {
			return data[pos : pos+4], true, false, pos + 4, true
		}
		return nil, false, false, pos, false
	case '{', '[':
		end, ok := skipBalanced(data, pos)
		if !ok {
			return nil, false, false, pos, false
		}
		return nil, false, false, end, true
	default:
		// Numbers, true, false: scan to the value end.
		i := pos
		for i < len(data) && !isJSONDelim(data[i]) {
			i++
		}
		if i == pos {
			return nil, false, false, pos, false
		}
		return nil, false, false, i, true
	}
}

// skipJSONValue skips one value, returning the next position.
func skipJSONValue(data []byte, pos int) (int, bool) {
	_, _, _, next, ok := scanJSONValue(data, pos)
	return next, ok
}

// isJSONDelim reports structural delimiters ending a scalar token.
func isJSONDelim(c byte) bool {
	return c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// skipBalanced skips one composite value (object/array) with string-aware
// nesting; returns the position past the closing bracket.
func skipBalanced(data []byte, pos int) (int, bool) {
	if pos >= len(data) || (data[pos] != '{' && data[pos] != '[') {
		return pos, false
	}
	depth := 0
	i := pos
	for i < len(data) {
		switch data[i] {
		case '"':
			_, next, ok := scanJSONString(data, i)
			if !ok {
				return pos, false
			}
			i = next
			continue
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
		i++
	}
	return pos, false
}

// StreamChoice is the typed view of one chunk choice. All keys are
// enumerated, so the outer decode validates them via validateChunkKeys.
type StreamChoice struct {
	Index        optInt      `json:"index"`
	Delta        StreamDelta `json:"delta"`
	FinishReason optString   `json:"finish_reason"`
	Logprobs     isNullFlag  `json:"logprobs"`
}

// StreamChunk is the typed view of one upstream chat chunk. Every field
// the map path would drop or normalize on is validated by TryFastChunk;
// anything abnormal routes to the map path.
type StreamChunk struct {
	ID                string         `json:"id"`
	Object            string         `json:"object"`
	Created           int64          `json:"created"`
	Model             optString      `json:"model"`
	Choices           []StreamChoice `json:"choices"`
	Usage             keySeen        `json:"usage"`
	Error             keySeen        `json:"error"`
	SystemFingerprint fpCheck        `json:"system_fingerprint"`
	ServiceTier       keySeen        `json:"service_tier"`
	Obfuscation       keySeen        `json:"obfuscation"`
	Moderation        keySeen        `json:"moderation"`
}

// FastChunk is the fast-path result, returned by value (strings only, no
// slices — copying it allocates nothing). Clean aliases the line's payload
// region, so the caller must not retain it past the line buffer's recycle.
type FastChunk struct {
	Clean []byte
	ID    string
	Model string
	// Content/HasContent mirror captureDelta: the choices[0] text delta
	// (empty when absent or non-string — both pass through verbatim).
	Content    string
	HasContent bool
	// Reasoning follows captureDelta precedence (reasoning_content, then
	// reasoning, then thinking). FoldReasoning is the rc/r-only text the
	// reasoning-in-content fold keys on (thinking is never folded).
	Reasoning     string
	HasReasoning  bool
	FoldReasoning string
	FinishReason  string
	Index         int
}

// TryFastChunk attempts the typed fast-path decode of one upstream SSE
// line. Returns drop when the line carries no chunk (mirroring
// SanitizeChunkMapped), fallback=true when the chunk needs the map path,
// or a populated FastChunk whose Clean bytes relay verbatim.
func TryFastChunk(line []byte, reasoningInContent string) (fc FastChunk, drop bool, fallback bool) {
	data, ok := parseSSEData(line)
	if !ok {
		return FastChunk{}, true, false
	}
	for _, m := range fastPathBypassMarkers {
		if bytes.Contains(data, m) {
			return FastChunk{}, false, true
		}
	}
	// Unknown top/choice keys are dropped downstream, so they need the map
	// path: validate key sets first (zero-alloc span walk), then decode
	// leniently with pooled Unmarshal instead of a per-chunk strict
	// Decoder. Malformed JSON fails both the validator and Unmarshal to
	// the same fallback (the relay's map path drops it).
	if !validateChunkKeys(data) {
		return FastChunk{}, false, true
	}
	var sc StreamChunk
	if err := json.Unmarshal(data, &sc); err != nil {
		return FastChunk{}, false, true
	}
	// Top-level shape (mirrors needsSanitize).
	if sc.Error {
		return FastChunk{}, false, true // error chunks are rebuilt entirely
	}
	if sc.ID == "" || sc.Object != "chat.completion.chunk" {
		return FastChunk{}, false, true // default id/object injected
	}
	if sc.Created <= 0 {
		return FastChunk{}, false, true // default created injected
	}
	if !sc.Model.isStr {
		return FastChunk{}, false, true // missing model normalized
	}
	if sc.Usage {
		return FastChunk{}, false, true // usage captured via map form
	}
	if sc.SystemFingerprint.present && !sc.SystemFingerprint.ok {
		return FastChunk{}, false, true // empty/non-string fingerprint dropped
	}
	// ServiceTier/Obfuscation/Moderation ride verbatim in both paths
	// (the map fast path does not null-check them either): ignored here.
	if len(sc.Choices) != 1 {
		if len(sc.Choices) == 0 {
			return FastChunk{}, true, false // dropped outright, no usage
		}
		return FastChunk{}, false, true // multi-choice: stay conservative
	}
	ch := &sc.Choices[0]
	if !ch.Index.present {
		return FastChunk{}, false, true // default index injected
	}
	if !ch.FinishReason.present {
		return FastChunk{}, false, true // explicit null injected
	}
	fr := ""
	if ch.FinishReason.isStr {
		fr = ch.FinishReason.str
	}
	// Non-string finish_reason passes through verbatim in both paths
	// (capture ignores it either way).
	if ch.Logprobs {
		return FastChunk{}, false, true // null logprobs dropped
	}
	d := &ch.Delta
	if !d.present || d.isNull {
		return FastChunk{}, false, true // empty delta injected
	}
	// Content: explicit null is deleted downstream; non-strings pass
	// through verbatim with no feed and no capture.
	var content string
	hasContent := false
	if d.Content.present {
		if d.Content.null {
			return FastChunk{}, false, true
		}
		if d.Content.isStr {
			content, hasContent = d.Content.str, true
		}
	}
	// Reasoning twins: exactly-one-present normalizes downstream, and any
	// explicit null is deleted — both need the map path. Non-strings too.
	if d.ReasoningContent.null || d.Reasoning.null {
		return FastChunk{}, false, true
	}
	rcP := d.ReasoningContent.present
	rP := d.Reasoning.present
	if rcP != rP {
		return FastChunk{}, false, true
	}
	var rcStr, rStr string
	if rcP {
		if !d.ReasoningContent.isStr || !d.Reasoning.isStr {
			return FastChunk{}, false, true
		}
		rcStr, rStr = d.ReasoningContent.str, d.Reasoning.str
	}
	// Thinking is captured when a string, ignored otherwise — verbatim
	// either way (the map path never normalizes it).
	var thinkStr string
	if d.Thinking.isStr {
		thinkStr = d.Thinking.str
	}
	// captureDelta precedence: reasoning_content, then reasoning, then
	// thinking. Only reasoning_content/reasoning feed the content fold.
	foldReasoning := rcStr
	if foldReasoning == "" {
		foldReasoning = rStr
	}
	reasoning := foldReasoning
	if reasoning == "" {
		reasoning = thinkStr
	}
	if reasoningInContent != "" && foldReasoning != "" {
		return FastChunk{}, false, true // fold mutates the delta
	}
	return FastChunk{
		Clean:         data,
		ID:            sc.ID,
		Model:         sc.Model.str,
		Content:       content,
		HasContent:    hasContent && content != "",
		Reasoning:     reasoning,
		HasReasoning:  reasoning != "",
		FoldReasoning: foldReasoning,
		FinishReason:  fr,
		Index:         ch.Index.v,
	}, false, false
}

// IsIdle reports whether the extractor holds no candidate state: no open
// block buffer and no pending partial opener. With idle state, a fragment
// carrying no candidate-opener bytes provably feeds as identity.
func (x *XMLToolCallExtractor) IsIdle() bool {
	return x.shape == xmlShapeNone && len(x.buf) == 0
}

// hasXMLCandidate reports whether content could open (or continue) a
// candidate tool-call block: a '<' (every literal and pipe opener starts
// with one) or a fence run (fenced-JSON blocks open on ``` + tag + '{').
// No '<' and no fence run provably means findOpener finds nothing and no
// partial opener can be pending.
func hasXMLCandidate(content string) bool {
	return strings.IndexByte(content, '<') >= 0 || strings.Contains(content, "```")
}

// FeedXMLContent feeds one content fragment through the stream's XML
// tool-call extractor and merges the outcome into the native delta
// fragments, exactly as the map-path feed did: safe text scrubs content,
// indexes past the native max (end_turn/decide pseudo-calls stripped).
// The idle fast path skips the extractor entirely when the fragment
// provably feeds as identity (saving the opener-scan per plain chunk).
// Returns the safe text, the merged tool_calls array, and the pipeline
// flags (textChanged, appended).
func FeedXMLContent(x *XMLToolCallExtractor, xmlCallIndex *int, native []any, content string) (text string, merged []any, textChanged, appended bool) {
	if content == "" {
		return "", native, false, false
	}
	if x.IsIdle() && !hasXMLCandidate(content) {
		return content, native, false, false
	}
	text, calls := x.Feed(content)
	if text == content && len(calls) == 0 {
		return content, native, false, false
	}
	tcs := native
	// Bump the synthetic floor past the max native index (float64-only:
	// inputs are wire entries; synthetics append only after the bump).
	for _, raw := range tcs {
		tc, _ := raw.(map[string]any)
		if tc == nil {
			continue
		}
		if i, ok := tc["index"].(float64); ok && int(i) >= *xmlCallIndex {
			*xmlCallIndex = int(i) + 1
		}
	}
	grew := false
	for _, call := range calls {
		if call.Function.Name == "end_turn" || call.Function.Name == "decide" {
			continue // strip-parity: never relay the proxy-injected pseudo-tool
		}
		tcs = append(tcs, ToolCallDeltaFragment(*xmlCallIndex, call))
		*xmlCallIndex++
		grew = true
	}
	// changed mirrors the old map-path feed: text scrubbed, or any call
	// extracted (even when every call was a stripped pseudo-tool).
	return text, tcs, text != content || len(calls) > 0, grew
}
