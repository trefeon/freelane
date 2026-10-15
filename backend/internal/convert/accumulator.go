package convert

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Non-streaming accumulator (ported from the retired gateway's
// CompletionAccumulator).
// ---------------------------------------------------------------------------

// toolCall is one assembled tool call: id/type/function.name come from the
// first fragment, function.arguments is concatenated across fragments.
// Join discipline: the first upstream id wins and stays stable through the
// relay (a straggler fragment carrying a different id for the same index
// never retargets the call the client already assembles); ids synthesized
// for fragments that never carried one derive deterministically from the
// accumulator id + index so the same turn always joins the same way.
type toolCall struct {
	ID             string       `json:"id"`
	Type           string       `json:"type"`
	Function       toolFunction `json:"function"`
	idFromUpstream bool
}

type toolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Accumulator assembles a non-streaming chat.completion response from
// upstream SSE lines. It is not safe for concurrent use (one stream, one
// accumulator).
type Accumulator struct {
	id                string
	created           int64
	model             string
	requestedModel    string // when set, overrides upstream model in Finish()
	contentParts      []string
	reasoningParts    []string
	finishReason      string
	usage             any
	systemFingerprint string
	toolCalls         map[int]*toolCall
	opts              Options
}

// NewAccumulator returns an accumulator with a fresh chatcmpl- id and
// created timestamp; model/id/created are refined by the first chunks seen.
func NewAccumulator() *Accumulator {
	return NewAccumulatorOpts(DefaultOptions())
}

// NewAccumulatorOpts is NewAccumulator with an explicit Options (issue
// #277): the reasoning-in-content fold mode for Finish is taken from opts
// instead of the process environment.
func NewAccumulatorOpts(opts Options) *Accumulator {
	return &Accumulator{
		id:        "chatcmpl-" + randHex(16),
		created:   time.Now().Unix(),
		toolCalls: make(map[int]*toolCall),
		opts:      opts,
	}
}

// SetRequestedModel overrides the model field in the final response.
// Use when the upstream returns a different model than what was requested
// (e.g. upstream pins to MIMO but client asked for DeepSeek).
func (a *Accumulator) SetRequestedModel(model string) {
	a.requestedModel = model
}

// Add parses one SSE data line (with or without "data: " prefix; [DONE] and
// non-data lines are ignored) and accumulates its content into the response.
func (a *Accumulator) Add(line []byte) error {
	data, ok := parseSSEData(line)
	if !ok {
		return nil
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		return nil
	}
	var chunk map[string]any
	if err := json.Unmarshal(data, &chunk); err != nil {
		return fmt.Errorf("convert: invalid chunk JSON: %w", err)
	}
	if errVal, ok := chunk["error"]; ok && errVal != nil {
		if errMap, ok := errVal.(map[string]any); ok {
			if msg, ok := errMap["message"].(string); ok && msg != "" {
				return fmt.Errorf("upstream error: %s", msg)
			}
		} else if errStr, ok := errVal.(string); ok && errStr != "" {
			return fmt.Errorf("upstream error: %s", errStr)
		}
		return fmt.Errorf("upstream error: %v", errVal)
	}
	a.accumulate(chunk)
	return nil
}

func (a *Accumulator) accumulate(chunk map[string]any) {
	if id, ok := chunk["id"].(string); ok && id != "" {
		a.id = id
	}
	if created, ok := numInt64(chunk["created"]); ok && created > 0 {
		a.created = created
	}
	if model, ok := chunk["model"].(string); ok && model != "" {
		a.model = model
	}
	if usage, ok := chunk["usage"]; ok && usage != nil {
		a.usage = usage
	}
	if fp, ok := chunk["system_fingerprint"].(string); ok && fp != "" {
		a.systemFingerprint = fp
	}
	for _, c := range choicesOf(chunk) {
		delta, _ := c["delta"].(map[string]any)
		if content, ok := delta["content"].(string); ok {
			a.contentParts = append(a.contentParts, content)
		}
		if rc, ok := delta["reasoning_content"].(string); ok && rc != "" {
			a.reasoningParts = append(a.reasoningParts, rc)
		} else if r, ok := delta["reasoning"].(string); ok && r != "" {
			a.reasoningParts = append(a.reasoningParts, r)
		}
		for _, tc := range toolCallsOf(delta) {
			a.addToolCall(tc)
		}
		if fr, ok := c["finish_reason"].(string); ok && fr != "" {
			a.finishReason = fr
		}
	}
}

// addToolCall stitches one tool-call fragment by index: id/type/name are
// taken from the first fragment that provides them, arguments are appended
// across fragments.
func (a *Accumulator) addToolCall(tc map[string]any) {
	index := 0
	if i, ok := numInt64(tc["index"]); ok {
		index = int(i)
	}
	cur, ok := a.toolCalls[index]
	if !ok {
		// Deterministic call_ prefix (OpenAI id convention) anchored to
		// this turn's accumulator id so parallel missing-id calls stay
		// distinct yet join the same way on every leg.
		cur = &toolCall{ID: fmt.Sprintf("call_%s_%d", shortAccID(a.id), index), Type: "function"}
		a.toolCalls[index] = cur
	}
	if id, ok := tc["id"].(string); ok && id != "" && !cur.idFromUpstream {
		cur.ID = id
		cur.idFromUpstream = true
	}
	if typ, ok := tc["type"].(string); ok && typ != "" {
		cur.Type = typ
	}
	if fn, ok := tc["function"].(map[string]any); ok {
		if name, ok := fn["name"].(string); ok && name != "" {
			cur.Function.Name = name
		}
		if args, ok := fn["arguments"].(string); ok && args != "" {
			cur.Function.Arguments += args
		}
	}
}

// Finish returns the assembled chat.completion response as compact JSON:
// content and reasoning_content are concatenated across chunks, tool_calls
// are stitched by index and sorted, finish_reason is the last non-empty one
// seen ("stop" when none), and usage is the last one seen (zeroed when none).
func (a *Accumulator) Finish() []byte {
	content := strings.Join(a.contentParts, "")
	// Issue #44: fold reasoning into message content for clients that don't
	// render the reasoning channel (same mode toggle as the streaming path).
	if tag := a.opts.ReasoningInContent; tag != "" {
		if rc := strings.Join(a.reasoningParts, ""); rc != "" {
			content = "<" + tag + ">" + rc + "</" + tag + ">" + content
		}
	}
	// Extract any inline XML tool calls emitted into content (e.g. from
	// Hermes/Qwen/MiMo models), even when native toolCalls are present:
	// a mixed turn carries both, and the streaming leg already delivers
	// both — the non-streaming Finish must not drop the XML half. The
	// extracted calls take indexes past the highest native key so they
	// can never collide with (or overwrite) a native call.
	var extracted []*toolCall
	content, extracted = extractXMLToolCalls(content)
	if len(extracted) == 0 && len(a.reasoningParts) > 0 {
		// Fallback: model might have emitted tool_call inside reasoning_content (smallcode finding / Tau2 fix)
		reasoningFull := strings.Join(a.reasoningParts, "")
		var cleanedReasoning string
		cleanedReasoning, extracted = extractXMLToolCalls(reasoningFull)
		if len(extracted) > 0 {
			a.reasoningParts = []string{cleanedReasoning}
		}
	}
	if len(extracted) > 0 {
		next := 0
		for k := range a.toolCalls {
			if k >= next {
				next = k + 1
			}
		}
		for _, tc := range extracted {
			// Deterministic synthesis: the extractor mints random call_
			// ids with no stream identity; re-anchor them to this
			// accumulator so the same turn joins the same way on every
			// leg (stable through relay, deterministic within the turn).
			tc.ID = fmt.Sprintf("call_%s_xml_%d", shortAccID(a.id), next)
			tc.idFromUpstream = false
			a.toolCalls[next] = tc
			next++
		}
	}
	// Scrub dangling tool XML tags from content
	content = danglingToolTagsRe.ReplaceAllString(content, "")
	content = strings.TrimSpace(content)

	var msgContent any = content
	if len(a.toolCalls) > 0 && content == "" {
		msgContent = nil
	}
	msg := map[string]any{
		"role":    "assistant",
		"content": msgContent,
		"refusal": nil,
	}
	if len(a.toolCalls) > 0 {
		keys := make([]int, 0, len(a.toolCalls))
		for k := range a.toolCalls {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		calls := make([]any, 0, len(keys))
		for _, k := range keys {
			calls = append(calls, a.toolCalls[k])
		}
		msg["tool_calls"] = calls
	}
	if rc := strings.Join(a.reasoningParts, ""); rc != "" {
		msg["reasoning_content"] = rc
	}
	usage := a.usage
	if usage == nil {
		usage = map[string]any{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
	}
	finish := a.finishReason
	if finish == "" {
		if len(a.toolCalls) > 0 {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}
	resp := map[string]any{
		"id":      a.id,
		"object":  "chat.completion",
		"created": a.created,
		"model":   a.model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       msg,
			"logprobs":      nil,
			"finish_reason": finish,
		}},
		"usage": usage,
	}
	// Override model when client requested a different one than upstream served.
	if a.requestedModel != "" {
		resp["model"] = a.requestedModel
	}
	if a.systemFingerprint != "" {
		resp["system_fingerprint"] = a.systemFingerprint
	}
	// Values came from encoding/json, so marshaling cannot fail.
	b, _ := json.Marshal(resp)
	return b
}

// shortAccID derives a short deterministic suffix from the accumulator's
// chatcmpl id for synthesized tool-call ids. The accumulator id is already
// unique per turn (upstream chatcmpl or a fresh random), so its tail keeps
// synthesized siblings distinct within the turn while staying stable for
// the turn's joins.
func shortAccID(accID string) string {
	s := strings.TrimPrefix(accID, "chatcmpl-")
	if len(s) > 8 {
		s = s[len(s)-8:]
	}
	if s == "" {
		s = "00000000"
	}
	return s
}

// xmlToolCallRegex matches XML-based tool calls such as:
//
//	<tool_call>
//	<function=bash>
//	<parameter=command>...</parameter>
//	</function>
//	</tool_call>
//
// or <tool_call>{"name":"...","arguments":{...}}</tool_call>
//
// ToolXMLName is the upstream's own canonical XML tag (issue #144; generated
// in toolnames_gen.go from common/src/tools/constants.ts — the CLI's stream
// parser util/stream-xml-parser.ts extracts exactly this tag from model output).
var (
	xmlToolCallBlockRe = regexp.MustCompile(`(?s)<tool_call>(.*?)</tool_call>|<` + ToolXMLName + `>(.*?)</` + ToolXMLName + `>|<function_call>(.*?)</function_call>|<\|?tool[_\-]?call[_\-]?start\|?>(.*?)<\|?tool[_\-]?call[_\-]?end\|?>|<tool_calls>(.*?)</tool_calls>`)
	fencedToolCallRe   = regexp.MustCompile("(?s)```(?:json|tool_?call)?\\s*\\n?(\\{\\s*\"(?:name|function|" + ToolNameParam + ")\"\\s*:\\s*.*?\\})\\s*\\n?```")
	xmlFunctionHeadRe  = regexp.MustCompile(`(?i)<function[=\s]+["']?([^>"\s]+)["']?>`)
	xmlParamRe         = regexp.MustCompile(`(?s)<parameter[=\s]+["']?([^>"\s]+)["']?>(.*?)</parameter>|<param[=\s]+["']?([^>"\s]+)["']?>(.*?)</param>`)
	danglingToolTagsRe = regexp.MustCompile(`(?i)</?(?:tool_call|tool_calls|` + "` + ToolXMLName + `" + `|function_call|function|parameter|param|\|?tool[_\-]?call[_\-]?(?:start|end)\|?)(?:[=\s][^>]*)?>`)
)

// extractXMLToolCalls parses text-based tool calls (Hermes/Qwen/MiMo XML format)
// that were emitted into content instead of native OpenAI tool_calls fields.
// It returns the cleaned content string and the extracted tool calls.
func extractXMLToolCalls(content string) (string, []*toolCall) {
	return extractXMLToolCallsBytes([]byte(content))
}

// extractXMLToolCallsBytes is the []byte-input form of extractXMLToolCalls.
// The streaming extractor feeds its pooled buffer straight in, avoiding a
// per-closed-block string conversion (issue #165). Submatch boundaries from
// the initial FindAll* pass are reused directly instead of re-matching each
// block with Find*Submatch.
func extractXMLToolCallsBytes(content []byte) (string, []*toolCall) {
	matches := xmlToolCallBlockRe.FindAllSubmatchIndex(content, -1)
	fencedMatches := fencedToolCallRe.FindAllSubmatchIndex(content, -1)
	if len(matches) == 0 && len(fencedMatches) == 0 {
		return string(content), nil
	}

	var calls []*toolCall

	// 1. Check XML block matches (<tool_call>...</tool_call>).
	// FindAllSubmatchIndex reports each alternation group's span; the
	// matching branch's group (1..5) carries the raw payload.
	for _, loc := range matches {
		raw := ""
		for g := 1; g <= 5 && 2*g+1 < len(loc); g++ {
			if loc[2*g] >= 0 && loc[2*g+1] > loc[2*g] {
				raw = string(content[loc[2*g]:loc[2*g+1]])
				break
			}
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}

		if tc := parseToolCallRaw(raw); tc != nil {
			calls = append(calls, tc)
		}
	}

	// 2. Check fenced code blocks (```json {"name": "..."} ```)
	if len(calls) == 0 {
		for _, loc := range fencedMatches {
			if len(loc) >= 4 && loc[2] >= 0 && loc[3] > loc[2] {
				raw := strings.TrimSpace(string(content[loc[2]:loc[3]]))
				if tc := parseToolCallRaw(raw); tc != nil {
					calls = append(calls, tc)
				}
			}
		}
	}

	if len(calls) == 0 {
		return string(content), nil
	}

	// Clean the tool_call blocks from content
	cleaned := xmlToolCallBlockRe.ReplaceAll(content, nil)
	cleaned = fencedToolCallRe.ReplaceAll(cleaned, nil)
	return strings.TrimSpace(string(cleaned)), calls
}

// parseToolCallRaw parses a single raw tool call string in either JSON or XML format.
func parseToolCallRaw(raw string) *toolCall {
	// Try direct JSON: {"name":"...", "arguments":{...}} / {"function":{...}} /
	// or the vendor's canonical ToolXMLName JSON keyed by ToolNameParam
	// (generated in toolnames_gen.go from common/src/tools/constants.ts):
	// {"cb_tool_name":"bash","command":"pwd","cb_easp":true}.
	if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
		var jObj map[string]any
		if err := json.Unmarshal([]byte(raw), &jObj); err == nil {
			name, _ := jObj["name"].(string)
			if name == "" {
				name, _ = jObj[ToolNameParam].(string)
			}
			if name == "" {
				if fnObj, ok := jObj["function"].(map[string]any); ok {
					name, _ = fnObj["name"].(string)
				} else {
					name, _ = jObj["function"].(string)
				}
			}
			if name != "" {
				var argsStr string
				if argsObj, ok := jObj["arguments"].(map[string]any); ok {
					if b, err := json.Marshal(argsObj); err == nil {
						argsStr = string(b)
					}
				} else if aStr, ok := jObj["arguments"].(string); ok {
					argsStr = aStr
				} else {
					// Vendor canonical shape: the remaining keys ARE the tool
					// input (ToolNameParam and the EndsAgentStepParam stop
					// sentinel are envelope params, never arguments — mirror
					// of the vendor's parseToolCallContent delete pair).
					args := make(map[string]any, len(jObj))
					for k, v := range jObj {
						if k == ToolNameParam || k == EndsAgentStepParam {
							continue
						}
						args[k] = v
					}
					if b, err := json.Marshal(args); err == nil {
						argsStr = string(b)
					}
				}
				if argsStr == "" {
					argsStr = "{}"
				}
				return &toolCall{
					ID:   "call_" + randHex(12),
					Type: "function",
					Function: toolFunction{
						Name:      name,
						Arguments: argsStr,
					},
				}
			}
		}
	}

	// Try XML format: <function=NAME><parameter=KEY>VAL</parameter></function>
	fnMatch := xmlFunctionHeadRe.FindStringSubmatch(raw)
	if len(fnMatch) >= 2 {
		fnName := strings.TrimSpace(fnMatch[1])
		paramMatches := xmlParamRe.FindAllStringSubmatch(raw, -1)
		argsMap := make(map[string]any)
		for _, pm := range paramMatches {
			pName := pm[1]
			pVal := pm[2]
			if pName == "" && len(pm) > 4 {
				pName = pm[3]
				pVal = pm[4]
			}
			pName = strings.TrimSpace(pName)
			pVal = strings.TrimSpace(pVal)
			argsMap[pName] = pVal
		}
		argsBytes, _ := json.Marshal(argsMap)
		return &toolCall{
			ID:   "call_" + randHex(12),
			Type: "function",
			Function: toolFunction{
				Name:      fnName,
				Arguments: string(argsBytes),
			},
		}
	}

	return nil
}

var (
	xmlStreamPipeOpenRe  = regexp.MustCompile(`<\|?tool[_\-]?call[_\-]?start\|?>`)
	xmlStreamPipeCloseRe = regexp.MustCompile(`<\|?tool[_\-]?call[_\-]?end\|?>`)
)

// xmlStreamShape identifies which block form an open candidate belongs to.
type xmlStreamShape int

const (
	xmlShapeNone xmlStreamShape = iota
	xmlShapeToolCall
	xmlShapeToolCalls
	xmlShapeVendorToolCall
	xmlShapeFunctionCall
	xmlShapePipe
	xmlShapeFence
	// xmlShapePending: buf holds a PARTIAL opener (a fragment ended
	// mid-tag, e.g. "<tool_ca"); the next fragment completes or refutes it.
	xmlShapePending
)

// xmlStreamClosers maps literal block shapes to their closing tag.
var xmlStreamClosers = map[xmlStreamShape]string{
	xmlShapeToolCall:       "</tool_call>",
	xmlShapeToolCalls:      "</tool_calls>",
	xmlShapeVendorToolCall: "</" + ToolXMLName + ">",
	xmlShapeFunctionCall:   "</function_call>",
}

// xmlStreamCloserBytes mirrors xmlStreamClosers as byte slices for the hot
// closerEnd lookup (bytes.Index over the pooled buffer — no per-chunk string
// conversion).
var xmlStreamCloserBytes = map[xmlStreamShape][]byte{
	xmlShapeToolCall:       []byte("</tool_call>"),
	xmlShapeToolCalls:      []byte("</tool_calls>"),
	xmlShapeVendorToolCall: []byte("</" + ToolXMLName + ">"),
	xmlShapeFunctionCall:   []byte("</function_call>"),
}

// xmlStreamLiteralOpeners lists the literal opener tags that may split
// across fragments (partial-opener withholding). The fence opener is
// handled separately (xmlStreamFencePending / xmlStreamFenceBrace).
var xmlStreamLiteralOpeners = []string{
	"<tool_call>",
	"<tool_calls>",
	"<" + ToolXMLName + ">",
	"<function_call>",
	"<|tool_call_start|>",
	"<tool_call_start>",
}

// ---------------------------------------------------------------------------
// Streaming XML tool-call extraction (parity with the non-streaming
// accumulator's extractXMLToolCalls at Finish).
//
// Models such as MiMo/Hermes/Qwen emit tool calls as XML/JSON text blocks
// inline in delta.content (<tool_call>, <codebuff_tool_call>,
// <function_call>, <|tool_call_start|>, or fenced JSON) instead of native
// delta.tool_calls. The accumulator can parse a complete response at Finish;
// streaming relays need everything incrementally because a block may span
// many SSE fragments and text BEFORE a block must be relayed immediately.
// ---------------------------------------------------------------------------

// maxStreamXMLBuffer bounds how much content one candidate tool-call block
// may buffer before it is flushed as plain text — false-positive recovery for
// prose that merely mentions an opener tag. A var so tests can shrink it.
var maxStreamXMLBuffer = 64 * 1024

// streamBufPool recycles the extractor's per-block accumulation buffer
// (issue #165: cut per-chunk heap allocations). Each stream owns one
// XMLToolCallExtractor and an extractor holds at most one pooled buffer at a
// time, so concurrent streams never touch the same backing array. Buffers
// that outgrew maxStreamXMLBuffer are dropped on release instead of pooled,
// so a pathological block cannot pin an oversized allocation in the pool.
var streamBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 512)
		return &b
	},
}

// acquireStreamBuf borrows a buffer from the pool, reset to length 0.
func acquireStreamBuf() []byte {
	b := *streamBufPool.Get().(*[]byte)
	return b[:0]
}

// releaseStreamBuf returns b to the pool for reuse, or drops it when it
// outgrew maxStreamXMLBuffer (bounded reuse — see streamBufPool).
func releaseStreamBuf(b []byte) {
	if cap(b) > maxStreamXMLBuffer {
		return
	}
	streamBufPool.Put(&b)
}

// XMLToolCallExtractor incrementally converts XML-based tool calls embedded
// in streamed content into native toolCall values. One instance per stream;
// not safe for concurrent use.
//
// Lifecycle: Feed(contentFragment) for every content delta in order; Flush()
// once at stream end (before the terminal frame). Feed returns the text that
// is safe to relay immediately (everything before the earliest candidate
// opener, plus any false-positive block that failed to parse) and any
// completed tool calls. Text inside a candidate block is withheld until the
// block closes or the buffer bound is exceeded.
type XMLToolCallExtractor struct {
	// buf accumulates the open candidate block. It is borrowed from
	// streamBufPool while a block is open and released (nil) once the block
	// closes, the buffer bound trips, or Flush runs.
	buf        []byte
	shape      xmlStreamShape
	fenceBrace int // xmlShapeFence: index in buf just past the opening '{'; -1 while the opener still awaits a '{' from a later fragment
}

// Feed processes one content fragment. It returns the fragment's safe text
// (possibly shorter than the input while a candidate block is open) and any
// tool calls that completed within it.
func (x *XMLToolCallExtractor) Feed(fragment string) (string, []*toolCall) {
	if x.shape == xmlShapePending {
		// A previous fragment ended with a partial opener (e.g. "<tool_ca" +
		// "ll>..."). Give the merged text one full-opener chance before
		// treating the withheld suffix as plain text.
		x.buf = append(x.buf, fragment...)
		s := string(x.buf)
		x.releaseBuf()
		x.shape = xmlShapeNone
		if idx := x.findOpener(s); idx >= 0 {
			fragment = s[idx:]
		} else if n := partialOpenerLen(s); n > 0 {
			// Still an opener prefix mid-tag: keep holding the (bounded)
			// suffix and emit only what precedes it.
			hold := s[len(s)-n:]
			x.buf = acquireStreamBuf()
			x.buf = append(x.buf, hold...)
			x.shape = xmlShapePending
			return s[:len(s)-n], nil
		} else {
			// Refuted: the withheld text was plain prose.
			return s, nil
		}
	}
	if len(x.buf) == 0 && x.findOpener(fragment) < 0 {
		// Fragment ends mid-opener: withhold the partial suffix so an opener
		// split across fragments still extracts (vendor findPartialTagMatch
		// parity). The hold is bounded by the longest opener, and the next
		// fragment emits or completes it — never silently drops it.
		if n := partialOpenerLen(fragment); n > 0 {
			hold := fragment[len(fragment)-n:]
			x.buf = acquireStreamBuf()
			x.buf = append(x.buf, hold...)
			x.shape = xmlShapePending
			return fragment[:len(fragment)-n], nil
		}
		return fragment, nil
	}
	var text strings.Builder
	var calls []*toolCall
	rest := fragment
	for {
		if len(x.buf) > 0 {
			// A candidate block is open: absorb the whole fragment (or the
			// remainder after a block just closed) before looking for its
			// closer — the closer may land in any later fragment.
			x.buf = append(x.buf, rest...)
			rest = ""
		} else {
			idx := x.findOpener(rest)
			if idx < 0 {
				text.WriteString(rest)
				return text.String(), calls
			}
			text.WriteString(rest[:idx])
			x.buf = acquireStreamBuf()
			x.buf = append(x.buf, rest[idx:]...)
			rest = ""
		}
		if end := x.closerEnd(); end >= 0 {
			// Parse the block straight from the pooled buffer; only the
			// remainder crosses a string boundary, and only before the
			// buffer is released — the pool may hand the backing array to
			// another stream's extractor the moment it is returned.
			_, parsed := extractXMLToolCallsBytes(x.buf[:end])
			if len(parsed) > 0 {
				calls = append(calls, parsed...)
			} else {
				text.WriteString(string(x.buf[:end])) // false positive: keep as plain text
			}
			rest = string(x.buf[end:])
			x.releaseBuf()
			x.shape = xmlShapeNone
			continue
		}
		if len(x.buf) > maxStreamXMLBuffer {
			text.WriteString(string(x.buf))
			x.releaseBuf()
			x.shape = xmlShapeNone
			return text.String(), calls
		}
		return text.String(), calls
	}
}

// Flush releases any still-open candidate block at stream end: complete but
// unclosed blocks are still parsed; the remainder is returned as text with
// dangling tool tags scrubbed (mirroring the accumulator's Finish).
func (x *XMLToolCallExtractor) Flush() (string, []*toolCall) {
	if len(x.buf) == 0 {
		return "", nil
	}
	// Parse from the pooled buffer before releasing it back to the pool.
	cleaned, calls := extractXMLToolCallsBytes(x.buf)
	x.releaseBuf()
	x.shape = xmlShapeNone
	if len(calls) > 0 {
		return cleaned, calls
	}
	// No calls parsed: extractXMLToolCallsBytes returned the buffer unchanged,
	// so scrubbing it is equivalent to scrubbing the raw buffered text.
	return danglingToolTagsRe.ReplaceAllString(cleaned, ""), nil
}

// releaseBuf returns the extractor's pooled buffer (if any) to the pool.
func (x *XMLToolCallExtractor) releaseBuf() {
	if b := x.buf; b != nil {
		x.buf = nil
		releaseStreamBuf(b)
	}
}

// findOpener returns the index of the earliest candidate block opener in s,
// or -1. For fenced blocks the opener counts once a '{' (after optional
// json/tool_call tag and whitespace) is visible — in this fragment, or, for
// a qualifying tag fence that ends the fragment, when a later fragment
// supplies the '{' (see xmlStreamFencePending).
func (x *XMLToolCallExtractor) findOpener(s string) int {
	best := -1
	// Literal openers.
	for shape, open := range map[xmlStreamShape]string{
		xmlShapeToolCall:       "<tool_call>",
		xmlShapeToolCalls:      "<tool_calls>",
		xmlShapeVendorToolCall: "<" + ToolXMLName + ">",
		xmlShapeFunctionCall:   "<function_call>",
	} {
		if i := strings.Index(s, open); i >= 0 && (best < 0 || i < best) {
			best = i
			x.shape = shape
		}
	}
	// Pipe form: <|tool_call_start|> / <tool_call_start>.
	if loc := xmlStreamPipeOpenRe.FindStringIndex(s); loc != nil && (best < 0 || loc[0] < best) {
		best = loc[0]
		x.shape = xmlShapePipe
	}
	// Fenced JSON: ```json {"name"... (opener counts once a '{' follows the
	// optional tag+whitespace — in this fragment, or via a split fence whose
	// qualifying tag ends the fragment and whose '{' arrives in a later one).
	// Only the earliest qualifying fence can win; a fence that loses to an
	// earlier literal must not clobber the chosen shape.
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], "```")
		if i < 0 {
			break
		}
		i += from
		if brace := xmlStreamFenceBrace([]byte(s), i+3); brace >= 0 {
			if best < 0 || i < best {
				best = i
				x.shape = xmlShapeFence
				// fenceBrace indexes buf, which Feed slices from best —
				// never the fragment s itself (brace and best are both
				// indexes into s; buf starts at best).
				x.fenceBrace = brace - best + 1
			}
			break // later fences are later still; the earliest one decided
		}
		// No '{' visible yet. A fence that ends the fragment with only a
		// qualifying tool-call tag after it (```json\n) may be a split
		// opener: hold it and let a later fragment supply the '{'. Plain
		// code fences (```go, ```py) and fences followed by real content
		// never qualify and are scanned past.
		if xmlStreamFencePending(s, i+3) {
			if best < 0 || i < best {
				best = i
				x.shape = xmlShapeFence
				x.fenceBrace = -1 // awaiting the '{' in a later fragment
			}
			break
		}
		from = i + 3
	}
	return best
}

// xmlStreamFenceBrace returns the index of the '{' that follows a fence
// opener token (optional json/tool_call tag + whitespace), or -1 when the
// fragment ends before a '{' is visible. A plain code fence (```go, ```py)
// never counts as a candidate opener.
func xmlStreamFenceBrace(s []byte, from int) int {
	if from >= len(s) {
		return -1
	}
	pos := from
	for pos < len(s) && (s[pos] == '-' || s[pos] == '_' || s[pos] >= 'a' && s[pos] <= 'z' || s[pos] >= 'A' && s[pos] <= 'Z') {
		pos++ // optional language tag (json, tool_call, tool-call, …)
	}
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t' || s[pos] == '\r' || s[pos] == '\n') {
		pos++
	}
	if pos < len(s) && s[pos] == '{' {
		return pos
	}
	return -1
}

// xmlStreamFencePending reports whether the text after a fence is only a
// qualifying tool-call language tag (json/tool_call family) plus whitespace
// and then the end of the fragment — the '{' that completes the opener may
// still arrive in a later fragment. A plain code fence (```go, ```py) or a
// fence followed by real content is never a pending opener.
func xmlStreamFencePending(s string, from int) bool {
	pos := from
	for pos < len(s) && (s[pos] == '-' || s[pos] == '_' || s[pos] >= 'a' && s[pos] <= 'z' || s[pos] >= 'A' && s[pos] <= 'Z') {
		pos++
	}
	if !isStreamFenceTag(s[from:pos]) {
		return false
	}
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t' || s[pos] == '\r' || s[pos] == '\n') {
		pos++
	}
	return pos == len(s)
}

// partialOpenerLen returns the length of the longest suffix of s that is a
// PROPER prefix of any literal opener (a complete opener never qualifies),
// or 0. It drives partial-opener withholding: a fragment ending mid-tag
// (e.g. "<tool_ca") is held so a later fragment can complete the opener.
func partialOpenerLen(s string) int {
	best := 0
	for _, open := range xmlStreamLiteralOpeners {
		maxL := len(s)
		if maxL >= len(open) {
			maxL = len(open) - 1
		}
		for l := maxL; l > best; l-- {
			if s[len(s)-l:] == open[:l] {
				best = l
				break
			}
		}
	}
	return best
}

// isStreamFenceTag reports whether a fence language tag is a tool-call
// family tag (json / tool_call variants), as opposed to a plain code
// language (go, py, bash, …) that must never open a block.
func isStreamFenceTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "json", "tool_call", "toolcall", "tool-call", ToolXMLName, "codebuff-tool-call":
		return true
	}
	return false
}

// xmlFenceCloseEnd returns the index just past the first closing fence in s
// at or after from that appears OUTSIDE a JSON string value (quotes toggle
// string state, backslash escapes are honored), or -1. A "```" inside a
// string value (e.g. {"a": "x ``` y"}) must not close the block.
func xmlFenceCloseEnd(s []byte, from int) int {
	inStr := false
	for i := from; i < len(s); i++ {
		c := s[i]
		if inStr {
			if c == '\\' {
				i++ // skip the escaped character
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '`':
			if i+2 < len(s) && s[i+1] == '`' && s[i+2] == '`' {
				return i + 3
			}
		}
	}
	return -1
}

// closerEnd returns the index just past the open candidate's closing tag in
// buf, or -1 while the block is still open.
func (x *XMLToolCallExtractor) closerEnd() int {
	switch x.shape {
	case xmlShapeToolCall, xmlShapeToolCalls, xmlShapeVendorToolCall, xmlShapeFunctionCall:
		if i := bytes.Index(x.buf, xmlStreamCloserBytes[x.shape]); i >= 0 {
			return i + len(xmlStreamClosers[x.shape])
		}
	case xmlShapePipe:
		if loc := xmlStreamPipeCloseRe.FindIndex(x.buf); loc != nil {
			return loc[1]
		}
	case xmlShapeFence:
		if x.fenceBrace < 0 {
			// Split opener: the '{' has not arrived yet. Confirm it against
			// the accumulated buffer (the fence always sits at index 0 of
			// buf); until the '{' shows, the block is still a candidate
			// and stays open (the 64 KiB bound / Flush recover false hits).
			if brace := xmlStreamFenceBrace(x.buf, 3); brace >= 0 {
				x.fenceBrace = brace + 1
			} else {
				return -1
			}
		}
		if i := xmlFenceCloseEnd(x.buf, x.fenceBrace); i >= 0 {
			return i
		}
	}
	return -1
}

// ToolCallDeltaFragment renders one extracted tool call as a native OpenAI
// streaming delta fragment, ready to append to delta["tool_calls"].
func ToolCallDeltaFragment(index int, tc *toolCall) map[string]any {
	return map[string]any{
		"index": index,
		"id":    tc.ID,
		"type":  tc.Type,
		"function": map[string]any{
			"name":      tc.Function.Name,
			"arguments": tc.Function.Arguments,
		},
	}
}
