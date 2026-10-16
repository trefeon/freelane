// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Frame synthesis: one JSON answer, re-emitted as the frame sequence the wire
// that asked for a stream decodes.
//
// A provider that answers a `stream: true` request with one JSON document — the
// aggregate lane's own behaviour, and any upstream that ignores the flag — has
// to be re-emitted as the frames the row's decoder reads: chunks for the chat
// wire, Anthropic events for the messages wire, Responses events for the
// responses wire. Each wire gets a terminal frame, always: a decoder that sees
// no terminal event reads a finished turn as a stream the provider cut, which
// the harness answers with a retry.
//
// REPRESENTATION: every returned string is one SSE frame's `data:` payload —
// the bytes after `data: ` up to the frame separator, exactly what the source
// hands its `onData` callback. The relay emits each one verbatim as
// `data: <payload>\n\n`. No `event:` line is carried, because the Anthropic
// events name their own type inside the JSON body, which is where the reader
// takes it from; and no `[DONE]` sentinel is synthesized, because the source
// emits none — each wire's terminal frame is what ends the turn.
//
// DEVIATIONS from the source, all deliberate and pinned by the tests:
//   - Objects are encoded with encoding/json, so keys come out in its sorted
//     order rather than in the source's insertion order, and U+2028/U+2029 are
//     escaped where JSON.stringify leaves them raw. Both are byte differences
//     only: the decoded values are the same. `<`, `>` and `&` are NOT escaped,
//     which is why the encoder is asked to leave HTML alone.
//   - The source labels synthesised frames with the row's `modelId`, which it
//     receives beside the payload; these builders take the payload alone, so
//     the label is the payload's own `model` field. A payload that names no
//     model is labelled with the empty string, the same frame shape the source
//     produces for an empty modelId.
//   - A frame whose value cannot be encoded as JSON is dropped rather than
//     reported. A payload decoded from the provider's own answer cannot produce
//     one — every JSON value encodes — so only a caller that hand-builds a map
//     around a non-JSON value (a channel, a NaN) can reach that path.
package gateway

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// SynthesizeChatFrames turns one chat-completion answer into the
// `chat.completion.chunk` frames the chat wire's decoder reads: one head frame
// per field it consumes — reasoning, then content, then one frame per tool call
// with the call's arguments — and a terminal chunk carrying the finish reason
// and the answer's usage.
//
// The frames carry no `[DONE]` sentinel: the terminal chunk is the end of the
// turn, exactly as in the source.
func SynthesizeChatFrames(completion map[string]any) []string {
	choice := chatChoice(completion)
	message, _ := choice["message"].(map[string]any)
	head := map[string]any{
		"id":      textOr(completion["id"], "aggregate"),
		"object":  "chat.completion.chunk",
		"created": numberOrNow(completion["created"]),
		"model":   jsText(completion["model"]),
	}
	frames := make([]string, 0, 4)
	if reasoning := chatReasoning(message); reasoning != "" {
		frames = appendFrame(frames, chatChunk(head,
			map[string]any{"role": "assistant", "reasoning_content": reasoning}, nil))
	}
	if content := chatContent(message); content != "" {
		frames = appendFrame(frames, chatChunk(head,
			map[string]any{"role": "assistant", "content": content}, nil))
	}
	calls, _ := message["tool_calls"].([]any)
	for index, call := range calls {
		toolCall, _ := call.(map[string]any)
		frames = appendFrame(frames, chatChunk(head,
			map[string]any{"tool_calls": []any{chatToolCall(toolCall, index)}}, nil))
	}
	terminal := chatChunk(head, map[string]any{}, textOr(choice["finish_reason"], "stop"))
	// `payload?.usage === undefined`: a key the answer did not carry is left
	// off the frame, while a key it carried as null is passed on as null.
	if usage, present := completion["usage"]; present {
		terminal["usage"] = usage
	}
	return appendFrame(frames, terminal)
}

// chatChoice is the answer's `choices?.[0] ?? {}`: a missing, empty or non-array
// `choices`, and a first entry that is not an object, all read as no choice at
// all, whose every field is then absent too. Reading a nil map is a Go no-op,
// so the caller needs no nil check of its own.
func chatChoice(completion map[string]any) map[string]any {
	choices, _ := completion["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	choice, _ := choices[0].(map[string]any)
	return choice
}

// chatChunk is one chunk over the shared head: the delta the decoder reads and,
// on the terminal chunk alone, the finish reason (`null` on every other).
func chatChunk(head, delta map[string]any, finishReason any) map[string]any {
	return map[string]any{
		"id":      head["id"],
		"object":  head["object"],
		"created": head["created"],
		"model":   head["model"],
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finishReason,
		}},
	}
}

// chatReasoning is the message's reasoning: `reasoning_content` when it is a
// string, `reasoning` when the first is not a string at all.
//
// Neither is trimmed — the source asks only whether the field is a string — so
// a whitespace-only field is a delta like any other, an empty string is not a
// delta, and the alias is not consulted once the primary field is a string.
func chatReasoning(message map[string]any) string {
	if reasoning, ok := message["reasoning_content"].(string); ok {
		return reasoning
	}
	reasoning, _ := message["reasoning"].(string)
	return reasoning
}

// chatContent is the message's text: a string as it stands, or the `text` of
// every content part joined — a part without a string `text` contributes
// nothing, and neither form is trimmed, so leading and trailing spaces are the
// answer's own.
func chatContent(message map[string]any) string {
	switch content := message["content"].(type) {
	case string:
		return content
	case []any:
		var text strings.Builder
		for _, part := range content {
			record, _ := part.(map[string]any)
			if value, ok := record["text"].(string); ok {
				text.WriteString(value)
			}
		}
		return text.String()
	}
	return ""
}

// chatToolCall is one tool call inside a delta: its position among the calls,
// its id — a call that named none is numbered — and its name and arguments,
// with a non-string arguments field reading as an empty one. None of the three
// is trimmed beyond the ids and names the source reads through `text()`: the
// argument JSON is passed on exactly as it arrived.
func chatToolCall(call map[string]any, index int) map[string]any {
	function, _ := call["function"].(map[string]any)
	id := jsText(call["id"])
	if id == "" {
		id = "call_" + strconv.Itoa(index)
	}
	arguments, _ := function["arguments"].(string)
	return map[string]any{
		"index":    index,
		"id":       id,
		"type":     "function",
		"function": map[string]any{"name": jsText(function["name"]), "arguments": arguments},
	}
}

// SynthesizeAnthropicFrames turns one message answer into the Anthropic event
// sequence the messages wire decodes: a `message_start`, then one
// start/delta/stop run per content block, then the `message_delta` naming the
// stop reason and the `message_stop` that ends the turn.
func SynthesizeAnthropicFrames(message map[string]any) []string {
	frames := make([]string, 0, 4)
	usage, hasUsage := anthropicUsage(message)
	start := map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":    textOr(message["id"], "aggregate"),
			"type":  "message",
			"role":  "assistant",
			"model": jsText(message["model"]),
		},
	}
	if hasUsage {
		start["message"].(map[string]any)["usage"] = usage
	}
	frames = appendFrame(frames, start)

	blocks, _ := message["content"].([]any)
	for index, block := range blocks {
		record, _ := block.(map[string]any)
		for _, frame := range anthropicBlockFrames(record, index) {
			frames = appendFrame(frames, frame)
		}
	}

	delta := map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason": textOr(message["stop_reason"], "end_turn"),
			// `?? null`: what the answer sent, or null when it sent nothing —
			// an empty stop sequence is a value, and is passed on as one.
			"stop_sequence": message["stop_sequence"],
		},
	}
	if hasUsage {
		outputTokens, _ := jsTrunc(usage["output_tokens"])
		delta["usage"] = map[string]any{"output_tokens": outputTokens}
	}
	frames = appendFrame(frames, delta)
	return appendFrame(frames, map[string]any{"type": "message_stop"})
}

// anthropicUsage is the answer's usage when it is a record: `usage` passed on
// unchanged in `message_start`, and read for its `output_tokens` count in
// `message_delta`. Anything that is not an object — absent, null, a string —
// reads as no usage at all, which is also why neither frame carries a `usage`
// key then.
func anthropicUsage(message map[string]any) (map[string]any, bool) {
	usage, ok := message["usage"].(map[string]any)
	return usage, ok && usage != nil
}

// anthropicBlockFrames is the start/delta/stop run one content block turns
// into. The block's type decides the vocabulary: a tool_use block streams its
// input as one `input_json_delta`, thinking and redacted_thinking stream their
// own deltas, and every other block — a text block, or a type this reader does
// not know — streams the block's `text`, standing in as `text` when the type is
// empty. The stop frame closes the block whatever it turned out to be, which is
// what keeps a block the decoder cannot read from swallowing the rest.
func anthropicBlockFrames(block map[string]any, index int) []map[string]any {
	blockType := jsText(block["type"])
	frames := make([]map[string]any, 0, 3)
	switch blockType {
	case "tool_use":
		id := jsText(block["id"])
		if id == "" {
			id = "toolu_" + strconv.Itoa(index)
		}
		frames = append(frames,
			map[string]any{
				"type":  "content_block_start",
				"index": index,
				"content_block": map[string]any{
					"type": "tool_use",
					"id":   id,
					"name": jsText(block["name"]),
				},
			},
			map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": anthropicInput(block)},
			})
	case "thinking", "redacted_thinking":
		frames = append(frames, map[string]any{
			"type":          "content_block_start",
			"index":         index,
			"content_block": map[string]any{"type": blockType},
		})
		if thinking, _ := block["thinking"].(string); thinking != "" {
			frames = append(frames, map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{"type": "thinking_delta", "thinking": thinking},
			})
		}
	default:
		if blockType == "" {
			blockType = "text"
		}
		frames = append(frames, map[string]any{
			"type":          "content_block_start",
			"index":         index,
			"content_block": map[string]any{"type": blockType},
		})
		if text, _ := block["text"].(string); text != "" {
			frames = append(frames, map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{"type": "text_delta", "text": text},
			})
		}
	}
	return append(frames, map[string]any{"type": "content_block_stop", "index": index})
}

// anthropicInput is the tool_use block's input as the JSON text of the one
// `input_json_delta` the decoder reassembles: the input serialised, and `{}`
// when the block carried none — the source's `JSON.stringify(input ?? {})`,
// whose fallback an unmarshalable input also takes.
func anthropicInput(block map[string]any) string {
	input := block["input"]
	if input == nil {
		return "{}"
	}
	encoded, ok := encodeJSON(input)
	if !ok {
		return "{}"
	}
	return encoded
}

// SynthesizeResponsesFrames turns one Responses answer into the event sequence
// the responses wire decodes: a delta per output item that carries text (the
// item's summary for reasoning, its content for a message), the item's own
// announcement and arguments delta for a function call, and the
// `response.completed` frame that ends the turn with the whole answer.
//
// The completed frame is the terminal one the decoder reads as a deliberate
// ending — without it a finished turn reads as a stream the provider cut.
func SynthesizeResponsesFrames(envelope map[string]any) []string {
	frames := make([]string, 0, 4)
	output, _ := envelope["output"].([]any)
	for index, item := range output {
		record, _ := item.(map[string]any)
		switch jsText(record["type"]) {
		case "reasoning":
			if delta := itemText(record["summary"]); delta != "" {
				frames = appendFrame(frames, responsesDelta("response.reasoning_summary_text.delta", record, index, delta))
			}
		case "message":
			if delta := itemText(record["content"]); delta != "" {
				frames = appendFrame(frames, responsesDelta("response.output_text.delta", record, index, delta))
			}
		case "function_call":
			frames = appendFrame(frames, map[string]any{
				"type":         "response.output_item.added",
				"output_index": index,
				"item":         record,
			})
			arguments, _ := record["arguments"].(string)
			frames = appendFrame(frames, map[string]any{
				"type":         "response.function_call_arguments.delta",
				"item_id":      jsText(record["id"]),
				"output_index": index,
				"delta":        arguments,
			})
		}
	}
	// `{...payload, model: text(payload?.model) || model}`: the answer as it
	// arrived, with its own model label — trimmed — in place of whatever the
	// answer put there.
	completed := make(map[string]any, len(envelope)+1)
	for key, value := range envelope {
		completed[key] = value
	}
	completed["model"] = jsText(envelope["model"])
	return appendFrame(frames, map[string]any{"type": "response.completed", "response": completed})
}

// responsesDelta is one text-carrying delta frame: the event's own type, the
// item it came from, its position in the output, and the delta itself.
func responsesDelta(event string, item map[string]any, index int, delta string) map[string]any {
	return map[string]any{
		"type":         event,
		"item_id":      jsText(item["id"]),
		"output_index": index,
		"delta":        delta,
	}
}

// itemText is the `text` of every part of an output item's list joined: a
// reasoning item's summary, or a message's content. A part without a string
// `text` contributes nothing, and a list that is absent or not an array reads
// as no text at all — which is why such an item produces no delta frame.
func itemText(value any) string {
	parts, _ := value.([]any)
	var text strings.Builder
	for _, part := range parts {
		record, _ := part.(map[string]any)
		if value, ok := record["text"].(string); ok {
			text.WriteString(value)
		}
	}
	return text.String()
}

// appendFrame encodes one frame object and appends its payload, in order.
func appendFrame(frames []string, object map[string]any) []string {
	payload, ok := encodeJSON(object)
	if !ok {
		return frames
	}
	return append(frames, payload)
}

// encodeJSON is JSON.stringify's side of this port: a value encoded the way the
// source stringifies its frames, HTML characters left alone (JSON.stringify
// escapes none; Go escapes three by default), and the newline the encoder
// appends cut off. The bool is false for a value that is not JSON — a caller
// error on the decoded-payload path, where every value is one.
func encodeJSON(value any) (string, bool) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", false
	}
	return strings.TrimSuffix(buf.String(), "\n"), true
}

// jsText is the source's `text(value)`: a trimmed non-empty string, and the
// empty string for every other value — a typeof guard, not a conversion, so a
// number in an id field names no id at all.
func jsText(value any) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return trimJS(text)
}

// textOr is the source's `text(value) || fallback`, the shape every caller
// picks its placeholder with.
func textOr(value any, fallback string) string {
	if text := jsText(value); text != "" {
		return text
	}
	return fallback
}

// jsTrunc is the source's `number(value)`: a positive finite number truncated
// towards zero, and false for anything else. Zero is in the false half, which
// is why a `created: 0` falls back to the clock exactly as an absent one does.
func jsTrunc(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		if number <= 0 || math.IsInf(number, 0) || math.IsNaN(number) {
			return 0, false
		}
		return math.Trunc(number), true
	case json.Number:
		parsed, err := number.Float64()
		if err != nil {
			return 0, false
		}
		return jsTrunc(parsed)
	}
	return 0, false
}

// numberOrNow is the source's `number(payload?.created) ?? Math.floor(Date.now()/1000)`:
// the answer's own timestamp when it named a positive one, the clock otherwise.
// The frame's creation stamp is a label, never an ordering fact.
func numberOrNow(value any) float64 {
	if created, ok := jsTrunc(value); ok {
		return created
	}
	return float64(time.Now().Unix())
}

// trimJS strips the whitespace JavaScript's `String.prototype.trim` strips from
// both ends. The source reads every id, name, type and reason through `text()`
// and so trims them; the content it streams is read raw and keeps its own
// leading and trailing spaces.
func trimJS(s string) string {
	return trimEndJS(trimStartJS(s))
}

// trimEndJS strips the trailing run of the whitespace trimStartJS knows: the
// same code points, from the other end.
func trimEndJS(s string) string {
	end := len(s)
	for end > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:end])
		if !isJSSpace(r) {
			break
		}
		end -= size
	}
	return s[:end]
}
