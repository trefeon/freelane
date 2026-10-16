package gateway_test

// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// The fixture tables below are the reference's own output: each was captured by
// driving the source's `postAggregateStreamed` (src/aggregate.js:521) against a
// loopback provider with the answers this port must handle — the same three
// wires scripts/aggregate-test.mjs:272-360 pins through the plugin's own
// decoder — and then normalised into the two shapes this port emits: key order
// (encoding/json's sorted order, the source's insertion order being a byte
// difference only) and the model label (the payload's own `model`, the frozen
// signature carrying no modelId). Every frame is therefore asserted
// byte-for-byte against the source's behaviour, terminal frames included: a
// decoder that sees no terminal event reads a finished turn as a stream the
// provider cut, which the harness answers with a retry.

import (
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"freelane/app/internal/gateway"
)

// frameCase is one provider answer and the exact frame payloads, in order, that
// the wire it belongs to must synthesise. `clock` marks the answers that named
// no usable timestamp, whose frames therefore carry capture-time stamps: those
// are compared with that one field neutralised, and the fallback itself is
// asserted by TestSynthesizeChatFramesCreatedFallsBackToTheClock.
type frameCase struct {
	name    string
	payload string
	clock   bool
	frames  []string
}

// framePayload is the map the relay hands a synthesizer: the provider's own
// answer, decoded the way encoding/json decodes one.
func framePayload(t *testing.T, raw string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("fixture payload does not decode: %v: %q", err, raw)
	}
	return payload
}

// decodeFrame parses one synthesised payload back into the object it carries.
func decodeFrame(t *testing.T, frame string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(frame), &decoded); err != nil {
		t.Fatalf("frame is not a JSON object: %v: %q", err, frame)
	}
	return decoded
}

// runFrameTable drives one wire's fixtures: the frames must match the
// reference's byte-for-byte, and every payload must be something the relay can
// emit as one `data:` frame — a single line of JSON, neither the `data: `
// prefix the relay adds nor a separator of its own.
func runFrameTable(t *testing.T, cases []frameCase, synthesize func(map[string]any) []string) {
	t.Helper()
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			frames := synthesize(framePayload(t, testCase.payload))
			assertFrames(t, testCase.clock, frames, testCase.frames)
			for index, frame := range frames {
				if strings.ContainsAny(frame, "\r\n") {
					t.Fatalf("frame %d carries a line break, so the relay cannot emit it as one frame: %q", index, frame)
				}
				if strings.HasPrefix(frame, "data:") {
					t.Fatalf("frame %d carries the SSE prefix the relay adds: %q", index, frame)
				}
				decodeFrame(t, frame)
			}
		})
	}
}

// assertFrames compares synthesised payloads with the reference's, in order.
func assertFrames(t *testing.T, clock bool, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("frame count = %d, want %d\ngot  %s\nwant %s",
			len(got), len(want), quoteFrames(got), quoteFrames(want))
	}
	for index := range want {
		if want[index] == got[index] {
			continue
		}
		if clock && neutralClock(got[index]) == neutralClock(want[index]) {
			continue
		}
		t.Errorf("frame %d\n got %s\nwant %s", index, strconv.Quote(got[index]), strconv.Quote(want[index]))
	}
}

// neutralClock is frame with its `created` stamp replaced by a fixed zero, so a
// frame the source stamped from the clock can still be compared byte-for-byte
// everywhere else. The field is the synthesizer's own, and the only `"created":`
// a chat chunk carries.
func neutralClock(frame string) string {
	const key = `"created":`
	start := strings.Index(frame, key)
	if start < 0 {
		return frame
	}
	value := start + len(key)
	end := value
	for end < len(frame) && frame[end] != ',' && frame[end] != '}' {
		end++
	}
	return frame[:value] + "0" + frame[end:]
}

// quoteFrames renders a frame list for a failure message.
func quoteFrames(frames []string) string {
	parts := make([]string, len(frames))
	for index, frame := range frames {
		parts[index] = strconv.Quote(frame)
	}
	return strings.Join(parts, " ")
}

// stringField is one field of a decoded frame as a string, empty when it is not
// one.
func stringField(record map[string]any, key string) string {
	text, _ := record[key].(string)
	return text
}

// numberField is one field of a decoded frame as a number, 0 when it is not
// one.
func numberField(record map[string]any, key string) float64 {
	number, _ := record[key].(float64)
	return number
}

var chatFixture = []frameCase{
	{
		name:    "chat_full",
		payload: "{\"id\":\"cmpl-1\",\"created\":1700000000,\"object\":\"chat.completion\",\"model\":\"gpt-oss-120b\",\"choices\":[{\"index\":0,\"message\":{\"role\":\"assistant\",\"reasoning_content\":\"deliberating\",\"content\":\"Aggregate answer\",\"tool_calls\":[{\"id\":\"call_9\",\"type\":\"function\",\"function\":{\"name\":\"read\",\"arguments\":\"{\\\"path\\\":\\\"y\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":5,\"prompt_tokens_details\":{\"cached_tokens\":4}}}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"reasoning_content\":\"deliberating\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-1\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{\"content\":\"Aggregate answer\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-1\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"{\\\"path\\\":\\\"y\\\"}\",\"name\":\"read\"},\"id\":\"call_9\",\"index\":0,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-1\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-1\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\",\"usage\":{\"completion_tokens\":5,\"prompt_tokens\":20,\"prompt_tokens_details\":{\"cached_tokens\":4}}}",
		},
	},
	{
		name:    "chat_minimal",
		payload: "{\"id\":\"cmpl-2\",\"created\":1700000000,\"model\":\"gpt-oss-120b\",\"choices\":[{\"index\":0,\"message\":{\"role\":\"assistant\",\"content\":\"hi\"}}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"content\":\"hi\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-2\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-2\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_reasoning_alias",
		payload: "{\"id\":\"cmpl-3\",\"created\":1700000000,\"model\":\"gpt-oss-120b\",\"choices\":[{\"index\":0,\"message\":{\"role\":\"assistant\",\"reasoning\":\"r2\",\"content\":\"\"},\"finish_reason\":\"length\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"reasoning_content\":\"r2\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-3\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"length\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-3\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_content_parts",
		payload: "{\"id\":\"cmpl-4\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"ab\"},{\"type\":\"output_text\",\"text\":\"cd\"},{\"type\":\"image\",\"image_url\":\"x\"}]},\"finish_reason\":\"stop\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"content\":\"abcd\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-4\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-4\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_two_tools",
		payload: "{\"id\":\"cmpl-5\",\"created\":1700000000,\"model\":\"gpt-oss-120b\",\"choices\":[{\"index\":0,\"message\":{\"tool_calls\":[{\"id\":\"x1\",\"type\":\"function\",\"function\":{\"name\":\"a\",\"arguments\":\"{\\\"a\\\":1}\"}},{\"function\":{\"name\":\"b\"}}]},\"finish_reason\":\"tool_calls\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"{\\\"a\\\":1}\",\"name\":\"a\"},\"id\":\"x1\",\"index\":0,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-5\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"\",\"name\":\"b\"},\"id\":\"call_1\",\"index\":1,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-5\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-5\",\"model\":\"gpt-oss-120b\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_usage_no_choices",
		payload: "{\"id\":\"cmpl-6\",\"created\":1700000000,\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":0}}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-6\",\"model\":\"\",\"object\":\"chat.completion.chunk\",\"usage\":{\"completion_tokens\":0,\"prompt_tokens\":3}}",
		},
	},
	{
		name:    "chat_finish_padded",
		payload: "{\"id\":\"   \",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{},\"finish_reason\":\" length \"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"length\",\"index\":0}],\"created\":1700000000,\"id\":\"aggregate\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_reasoning_blank_content",
		payload: "{\"id\":\"cmpl-8\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"reasoning_content\":\" \",\"content\":\"\"}}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"reasoning_content\":\" \",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-8\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-8\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_tool_trim",
		payload: "{\"id\":\"cmpl-9\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"tool_calls\":[{\"id\":\"  \",\"type\":\"function\",\"function\":{\"name\":\"  read  \",\"arguments\":\" { } \"}}]},\"finish_reason\":\"tool_calls\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\" { } \",\"name\":\"read\"},\"id\":\"call_0\",\"index\":0,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-9\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-9\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_tool_arguments_nonstring",
		payload: "{\"id\":\"cmpl-10\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"tool_calls\":[{\"id\":\"c\",\"function\":{\"name\":\"n\",\"arguments\":{\"a\":1}}}]},\"finish_reason\":\"tool_calls\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"\",\"name\":\"n\"},\"id\":\"c\",\"index\":0,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-10\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-10\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_content_empty",
		payload: "{\"id\":\"cmpl-11\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"content\":\"\"}}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-11\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_empty_object",
		payload: "{}",
		clock:   true,
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1792180367,\"id\":\"aggregate\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_null",
		payload: "null",
		clock:   true,
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1792180367,\"id\":\"aggregate\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_choices_empty",
		payload: "{\"id\":\"cmpl-12\",\"created\":1700000000,\"choices\":[]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-12\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_model_id_blank",
		payload: "{\"id\":\"cmpl-13\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{}}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-13\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_usage_null",
		payload: "{\"id\":\"cmpl-14\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"content\":\"x\"}}],\"usage\":null}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"content\":\"x\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-14\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-14\",\"model\":\"\",\"object\":\"chat.completion.chunk\",\"usage\":null}",
		},
	},
	{
		name:    "chat_content_html",
		payload: "{\"id\":\"cmpl-15\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"content\":\"a<b>&\\\"c\\\" 'd'\"},\"finish_reason\":\"stop\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"content\":\"a<b>&\\\"c\\\" 'd'\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-15\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-15\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_content_unicode",
		payload: "{\"id\":\"cmpl-20\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"content\":\"naïve 你好 🙂\"},\"finish_reason\":\"stop\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"content\":\"naïve 你好 🙂\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-20\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-20\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_tool_calls_not_array",
		payload: "{\"id\":\"cmpl-16\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"tool_calls\":\"nope\"}}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-16\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_message_not_object",
		payload: "{\"id\":\"cmpl-17\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":\"nope\",\"finish_reason\":\"stop\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-17\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_reasoning_precedence",
		payload: "{\"id\":\"cmpl-18\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"reasoning_content\":42,\"reasoning\":\"alias\"}}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"reasoning_content\":\"alias\",\"role\":\"assistant\"},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-18\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-18\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_tool_function_missing",
		payload: "{\"id\":\"cmpl-19\",\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"tool_calls\":[{\"id\":\"x1\"},null]},\"finish_reason\":\"tool_calls\"}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"\",\"name\":\"\"},\"id\":\"x1\",\"index\":0,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-19\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"\",\"name\":\"\"},\"id\":\"call_1\",\"index\":1,\"type\":\"function\"}]},\"finish_reason\":null,\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-19\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\",\"index\":0}],\"created\":1700000000,\"id\":\"cmpl-19\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
	{
		name:    "chat_fields_nonstring",
		payload: "{\"id\":7,\"created\":1700000000,\"choices\":[{\"index\":0,\"message\":{\"content\":5,\"reasoning\":6,\"tool_calls\":7},\"finish_reason\":42}]}",
		frames: []string{
			"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"created\":1700000000,\"id\":\"aggregate\",\"model\":\"\",\"object\":\"chat.completion.chunk\"}",
		},
	},
}

var anthropicFixture = []frameCase{
	{
		name:    "anthropic_full",
		payload: "{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-4-20250514\",\"content\":[{\"type\":\"thinking\",\"thinking\":\"hmm\"},{\"type\":\"text\",\"text\":\"Hello\"},{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read\",\"input\":{\"path\":\"z\"}}],\"stop_reason\":\"tool_use\",\"usage\":{\"input_tokens\":7,\"output_tokens\":3}}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_1\",\"model\":\"claude-sonnet-4-20250514\",\"role\":\"assistant\",\"type\":\"message\",\"usage\":{\"input_tokens\":7,\"output_tokens\":3}},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"thinking\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"thinking\":\"hmm\",\"type\":\"thinking_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"content_block\":{\"type\":\"text\"},\"index\":1,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"text\":\"Hello\",\"type\":\"text_delta\"},\"index\":1,\"type\":\"content_block_delta\"}",
			"{\"index\":1,\"type\":\"content_block_stop\"}",
			"{\"content_block\":{\"id\":\"toolu_1\",\"name\":\"read\",\"type\":\"tool_use\"},\"index\":2,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"partial_json\":\"{\\\"path\\\":\\\"z\\\"}\",\"type\":\"input_json_delta\"},\"index\":2,\"type\":\"content_block_delta\"}",
			"{\"index\":2,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"type\":\"message_delta\",\"usage\":{\"output_tokens\":3}}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_text_only",
		payload: "{\"id\":\"msg_2\",\"content\":[{\"type\":\"text\",\"text\":\"Hello\"}],\"stop_reason\":\"end_turn\",\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_2\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\",\"usage\":{\"input_tokens\":5,\"output_tokens\":2}},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"text\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"text\":\"Hello\",\"type\":\"text_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\",\"usage\":{\"output_tokens\":2}}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_tool_input_string",
		payload: "{\"id\":\"msg_3\",\"content\":[{\"type\":\"tool_use\",\"id\":\"toolu_2\",\"name\":\"read\",\"input\":\"raw\"}],\"stop_reason\":\"tool_use\"}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_3\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"id\":\"toolu_2\",\"name\":\"read\",\"type\":\"tool_use\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"partial_json\":\"\\\"raw\\\"\",\"type\":\"input_json_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_tool_input_absent",
		payload: "{\"id\":\"msg_4\",\"content\":[{\"type\":\"tool_use\",\"id\":\"toolu_3\",\"name\":\"read\"}],\"stop_reason\":\"tool_use\"}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_4\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"id\":\"toolu_3\",\"name\":\"read\",\"type\":\"tool_use\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"partial_json\":\"{}\",\"type\":\"input_json_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_tool_input_number",
		payload: "{\"id\":\"msg_5\",\"content\":[{\"type\":\"tool_use\",\"name\":\"read\",\"input\":0}]}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_5\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"id\":\"toolu_0\",\"name\":\"read\",\"type\":\"tool_use\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"partial_json\":\"0\",\"type\":\"input_json_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_redacted_thinking",
		payload: "{\"id\":\"msg_6\",\"content\":[{\"type\":\"redacted_thinking\",\"data\":\"AAAA\"}]}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_6\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"redacted_thinking\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_thinking_no_text",
		payload: "{\"id\":\"msg_7\",\"content\":[{\"type\":\"thinking\"},{\"type\":\"text\",\"text\":\"x\"}]}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_7\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"thinking\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"content_block\":{\"type\":\"text\"},\"index\":1,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"text\":\"x\",\"type\":\"text_delta\"},\"index\":1,\"type\":\"content_block_delta\"}",
			"{\"index\":1,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_no_content",
		payload: "{\"id\":\"msg_8\",\"stop_sequence\":\"STOP_X\"}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_8\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":\"STOP_X\"},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_usage_string",
		payload: "{\"id\":\"msg_9\",\"content\":[],\"usage\":\"nope\"}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_9\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_usage_empty",
		payload: "{\"id\":\"msg_10\",\"content\":[],\"usage\":{}}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_10\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\",\"usage\":{}},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\",\"usage\":{\"output_tokens\":0}}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_usage_output_padded",
		payload: "{\"id\":\"msg_11\",\"content\":[],\"usage\":{\"output_tokens\":2.9}}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_11\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\",\"usage\":{\"output_tokens\":2.9}},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\",\"usage\":{\"output_tokens\":2}}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_unknown_block",
		payload: "{\"id\":\"msg_12\",\"content\":[{\"type\":\"image\",\"text\":\"cap\"}]}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_12\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"image\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"text\":\"cap\",\"type\":\"text_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_blank_block_type",
		payload: "{\"id\":\"msg_13\",\"content\":[{\"type\":\"  \",\"text\":\"fallback\"}]}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_13\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"text\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"text\":\"fallback\",\"type\":\"text_delta\"},\"index\":0,\"type\":\"content_block_delta\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_empty_object",
		payload: "{}",
		frames: []string{
			"{\"message\":{\"id\":\"aggregate\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_null",
		payload: "null",
		frames: []string{
			"{\"message\":{\"id\":\"aggregate\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_stop_padded",
		payload: "{\"id\":\"msg_14\",\"content\":[],\"stop_reason\":\" max_tokens \",\"stop_sequence\":\"\"}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_14\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"max_tokens\",\"stop_sequence\":\"\"},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_content_not_array",
		payload: "{\"id\":\"msg_15\",\"content\":\"text\"}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_15\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_block_not_object",
		payload: "{\"id\":\"msg_16\",\"content\":[\"nope\"]}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_16\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"text\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_stop_reason_number",
		payload: "{\"id\":\"msg_17\",\"content\":[],\"stop_reason\":42}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_17\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_usage_null",
		payload: "{\"id\":\"msg_18\",\"content\":[],\"usage\":null}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_18\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_usage_no_output_tokens",
		payload: "{\"id\":\"msg_19\",\"content\":[],\"usage\":{\"input_tokens\":3}}",
		frames: []string{
			"{\"message\":{\"id\":\"msg_19\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\",\"usage\":{\"input_tokens\":3}},\"type\":\"message_start\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\",\"usage\":{\"output_tokens\":0}}",
			"{\"type\":\"message_stop\"}",
		},
	},
	{
		name:    "anthropic_fields_nonstring",
		payload: "{\"id\":8,\"content\":[[\"nested\"],{\"type\":\"tool_use\",\"name\":5,\"input\":[]}],\"stop_reason\":\"end_turn\"}",
		frames: []string{
			"{\"message\":{\"id\":\"aggregate\",\"model\":\"\",\"role\":\"assistant\",\"type\":\"message\"},\"type\":\"message_start\"}",
			"{\"content_block\":{\"type\":\"text\"},\"index\":0,\"type\":\"content_block_start\"}",
			"{\"index\":0,\"type\":\"content_block_stop\"}",
			"{\"content_block\":{\"id\":\"toolu_1\",\"name\":\"\",\"type\":\"tool_use\"},\"index\":1,\"type\":\"content_block_start\"}",
			"{\"delta\":{\"partial_json\":\"[]\",\"type\":\"input_json_delta\"},\"index\":1,\"type\":\"content_block_delta\"}",
			"{\"index\":1,\"type\":\"content_block_stop\"}",
			"{\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"type\":\"message_delta\"}",
			"{\"type\":\"message_stop\"}",
		},
	},
}

var responsesFixture = []frameCase{
	{
		name:    "responses_full",
		payload: "{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-5.5\",\"output\":[{\"type\":\"reasoning\",\"id\":\"rs_1\",\"summary\":[{\"type\":\"summary_text\",\"text\":\"pondering\"}]},{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Responses answer\",\"annotations\":[]}]},{\"type\":\"function_call\",\"id\":\"fc_1\",\"call_id\":\"call_r1\",\"name\":\"read\",\"arguments\":\"{\\\"path\\\":\\\"r\\\"}\"}],\"usage\":{\"input_tokens\":14,\"output_tokens\":6,\"input_tokens_details\":{\"cached_tokens\":2},\"output_tokens_details\":{\"reasoning_tokens\":1}}}",
		frames: []string{
			"{\"delta\":\"pondering\",\"item_id\":\"rs_1\",\"output_index\":0,\"type\":\"response.reasoning_summary_text.delta\"}",
			"{\"delta\":\"Responses answer\",\"item_id\":\"msg_1\",\"output_index\":1,\"type\":\"response.output_text.delta\"}",
			"{\"item\":{\"arguments\":\"{\\\"path\\\":\\\"r\\\"}\",\"call_id\":\"call_r1\",\"id\":\"fc_1\",\"name\":\"read\",\"type\":\"function_call\"},\"output_index\":2,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"{\\\"path\\\":\\\"r\\\"}\",\"item_id\":\"fc_1\",\"output_index\":2,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-5.5\",\"object\":\"response\",\"output\":[{\"id\":\"rs_1\",\"summary\":[{\"text\":\"pondering\",\"type\":\"summary_text\"}],\"type\":\"reasoning\"},{\"content\":[{\"annotations\":[],\"text\":\"Responses answer\",\"type\":\"output_text\"}],\"id\":\"msg_1\",\"role\":\"assistant\",\"type\":\"message\"},{\"arguments\":\"{\\\"path\\\":\\\"r\\\"}\",\"call_id\":\"call_r1\",\"id\":\"fc_1\",\"name\":\"read\",\"type\":\"function_call\"}],\"status\":\"completed\",\"usage\":{\"input_tokens\":14,\"input_tokens_details\":{\"cached_tokens\":2},\"output_tokens\":6,\"output_tokens_details\":{\"reasoning_tokens\":1}}},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_text_only",
		payload: "{\"id\":\"resp_2\",\"status\":\"completed\",\"model\":\"m2\",\"output\":[{\"type\":\"message\",\"id\":\"msg_2\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hi\"},{\"type\":\"refusal\",\"refusal\":\"no\"}]}]}",
		frames: []string{
			"{\"delta\":\"Hi\",\"item_id\":\"msg_2\",\"output_index\":0,\"type\":\"response.output_text.delta\"}",
			"{\"response\":{\"id\":\"resp_2\",\"model\":\"m2\",\"output\":[{\"content\":[{\"text\":\"Hi\",\"type\":\"output_text\"},{\"refusal\":\"no\",\"type\":\"refusal\"}],\"id\":\"msg_2\",\"type\":\"message\"}],\"status\":\"completed\"},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_reasoning_empty_summary",
		payload: "{\"id\":\"resp_3\",\"output\":[{\"type\":\"reasoning\",\"id\":\"rs_2\",\"summary\":[]},{\"type\":\"reasoning\",\"id\":\"rs_3\",\"summary\":[{\"type\":\"summary_text\"}]}]}",
		frames: []string{
			"{\"response\":{\"id\":\"resp_3\",\"model\":\"\",\"output\":[{\"id\":\"rs_2\",\"summary\":[],\"type\":\"reasoning\"},{\"id\":\"rs_3\",\"summary\":[{\"type\":\"summary_text\"}],\"type\":\"reasoning\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_summary_mixed",
		payload: "{\"id\":\"resp_4\",\"output\":[{\"type\":\"reasoning\",\"id\":\"rs_4\",\"summary\":[{\"text\":\"a\"},{\"type\":\"summary_text\"},{\"text\":\"b\"},{\"text\":7}]}]}",
		frames: []string{
			"{\"delta\":\"ab\",\"item_id\":\"rs_4\",\"output_index\":0,\"type\":\"response.reasoning_summary_text.delta\"}",
			"{\"response\":{\"id\":\"resp_4\",\"model\":\"\",\"output\":[{\"id\":\"rs_4\",\"summary\":[{\"text\":\"a\"},{\"type\":\"summary_text\"},{\"text\":\"b\"},{\"text\":7}],\"type\":\"reasoning\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_fc_no_arguments",
		payload: "{\"id\":\"resp_5\",\"output\":[{\"type\":\"function_call\",\"id\":\"fc_2\",\"call_id\":\"call_r2\",\"name\":\"read\"}]}",
		frames: []string{
			"{\"item\":{\"call_id\":\"call_r2\",\"id\":\"fc_2\",\"name\":\"read\",\"type\":\"function_call\"},\"output_index\":0,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"\",\"item_id\":\"fc_2\",\"output_index\":0,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"response\":{\"id\":\"resp_5\",\"model\":\"\",\"output\":[{\"call_id\":\"call_r2\",\"id\":\"fc_2\",\"name\":\"read\",\"type\":\"function_call\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_fc_numeric_arguments",
		payload: "{\"id\":\"resp_6\",\"output\":[{\"type\":\"function_call\",\"id\":\"fc_3\",\"name\":\"read\",\"arguments\":42}]}",
		frames: []string{
			"{\"item\":{\"arguments\":42,\"id\":\"fc_3\",\"name\":\"read\",\"type\":\"function_call\"},\"output_index\":0,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"\",\"item_id\":\"fc_3\",\"output_index\":0,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"response\":{\"id\":\"resp_6\",\"model\":\"\",\"output\":[{\"arguments\":42,\"id\":\"fc_3\",\"name\":\"read\",\"type\":\"function_call\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_fc_blank_id",
		payload: "{\"id\":\"resp_7\",\"output\":[{\"type\":\"function_call\",\"id\":\"  \",\"name\":\"read\",\"arguments\":\"{}\"}]}",
		frames: []string{
			"{\"item\":{\"arguments\":\"{}\",\"id\":\"  \",\"name\":\"read\",\"type\":\"function_call\"},\"output_index\":0,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"{}\",\"item_id\":\"\",\"output_index\":0,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"response\":{\"id\":\"resp_7\",\"model\":\"\",\"output\":[{\"arguments\":\"{}\",\"id\":\"  \",\"name\":\"read\",\"type\":\"function_call\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_unknown_item",
		payload: "{\"id\":\"resp_8\",\"output\":[{\"type\":\"web_search_call\",\"id\":\"ws_1\"},{\"type\":\"  \",\"id\":\"x\"}]}",
		frames: []string{
			"{\"response\":{\"id\":\"resp_8\",\"model\":\"\",\"output\":[{\"id\":\"ws_1\",\"type\":\"web_search_call\"},{\"id\":\"x\",\"type\":\"  \"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_model_blank",
		payload: "{\"id\":\"resp_9\",\"model\":\"   \",\"output\":[]}",
		frames: []string{
			"{\"response\":{\"id\":\"resp_9\",\"model\":\"\",\"output\":[]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_empty_object",
		payload: "{}",
		frames: []string{
			"{\"response\":{\"model\":\"\"},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_null",
		payload: "null",
		frames: []string{
			"{\"response\":{\"model\":\"\"},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_output_not_array",
		payload: "{\"id\":\"resp_10\",\"output\":\"nope\"}",
		frames: []string{
			"{\"response\":{\"id\":\"resp_10\",\"model\":\"\",\"output\":\"nope\"},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_item_not_object",
		payload: "{\"id\":\"resp_11\",\"output\":[\"nope\",7]}",
		frames: []string{
			"{\"response\":{\"id\":\"resp_11\",\"model\":\"\",\"output\":[\"nope\",7]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_extra_keys",
		payload: "{\"id\":\"resp_12\",\"object\":\"response\",\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":9}}",
		frames: []string{
			"{\"response\":{\"id\":\"resp_12\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"model\":\"\",\"object\":\"response\",\"output\":[],\"status\":\"incomplete\",\"usage\":{\"input_tokens\":1,\"output_tokens\":9}},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_fc_id_nonstring",
		payload: "{\"id\":\"resp_13\",\"output\":[{\"type\":\"function_call\",\"id\":5,\"call_id\":\"call_r3\",\"name\":\"read\",\"arguments\":\"{}\"}]}",
		frames: []string{
			"{\"item\":{\"arguments\":\"{}\",\"call_id\":\"call_r3\",\"id\":5,\"name\":\"read\",\"type\":\"function_call\"},\"output_index\":0,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"{}\",\"item_id\":\"\",\"output_index\":0,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"response\":{\"id\":\"resp_13\",\"model\":\"\",\"output\":[{\"arguments\":\"{}\",\"call_id\":\"call_r3\",\"id\":5,\"name\":\"read\",\"type\":\"function_call\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_two_function_calls",
		payload: "{\"id\":\"resp_14\",\"output\":[{\"type\":\"function_call\",\"id\":\"fc_4\",\"name\":\"a\",\"arguments\":\"{\\\"a\\\":1}\"},{\"type\":\"function_call\",\"id\":\"fc_5\",\"name\":\"b\",\"arguments\":\"{\\\"b\\\":2}\"},{\"type\":\"message\",\"id\":\"msg_3\",\"content\":[{\"type\":\"output_text\",\"text\":\"done\"}]}]}",
		frames: []string{
			"{\"item\":{\"arguments\":\"{\\\"a\\\":1}\",\"id\":\"fc_4\",\"name\":\"a\",\"type\":\"function_call\"},\"output_index\":0,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"{\\\"a\\\":1}\",\"item_id\":\"fc_4\",\"output_index\":0,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"item\":{\"arguments\":\"{\\\"b\\\":2}\",\"id\":\"fc_5\",\"name\":\"b\",\"type\":\"function_call\"},\"output_index\":1,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"{\\\"b\\\":2}\",\"item_id\":\"fc_5\",\"output_index\":1,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"delta\":\"done\",\"item_id\":\"msg_3\",\"output_index\":2,\"type\":\"response.output_text.delta\"}",
			"{\"response\":{\"id\":\"resp_14\",\"model\":\"\",\"output\":[{\"arguments\":\"{\\\"a\\\":1}\",\"id\":\"fc_4\",\"name\":\"a\",\"type\":\"function_call\"},{\"arguments\":\"{\\\"b\\\":2}\",\"id\":\"fc_5\",\"name\":\"b\",\"type\":\"function_call\"},{\"content\":[{\"text\":\"done\",\"type\":\"output_text\"}],\"id\":\"msg_3\",\"type\":\"message\"}]},\"type\":\"response.completed\"}",
		},
	},
	{
		name:    "responses_fields_nonstring",
		payload: "{\"id\":9,\"output\":[{\"type\":\"function_call\",\"id\":5,\"name\":6,\"arguments\":\"x\"},{\"type\":\"message\",\"id\":\"m\",\"content\":[[\"x\"],7]},{\"type\":\"reasoning\",\"id\":[\"x\"],\"summary\":\"nope\"}]}",
		frames: []string{
			"{\"item\":{\"arguments\":\"x\",\"id\":5,\"name\":6,\"type\":\"function_call\"},\"output_index\":0,\"type\":\"response.output_item.added\"}",
			"{\"delta\":\"x\",\"item_id\":\"\",\"output_index\":0,\"type\":\"response.function_call_arguments.delta\"}",
			"{\"response\":{\"id\":9,\"model\":\"\",\"output\":[{\"arguments\":\"x\",\"id\":5,\"name\":6,\"type\":\"function_call\"},{\"content\":[[\"x\"],7],\"id\":\"m\",\"type\":\"message\"},{\"id\":[\"x\"],\"summary\":\"nope\",\"type\":\"reasoning\"}]},\"type\":\"response.completed\"}",
		},
	},
}

// TestSynthesizeChatFrames pins the chat wire against the reference, and the
// shape every chat answer shares: the terminal chunk is the one frame that
// names a finish reason — a decoder reading one earlier ends the turn early —
// and it is also the frame the answer's usage travels on, when the answer
// carried any.
func TestSynthesizeChatFrames(t *testing.T) {
	runFrameTable(t, chatFixture, gateway.SynthesizeChatFrames)

	for _, testCase := range chatFixture {
		t.Run(testCase.name, func(t *testing.T) {
			payload := framePayload(t, testCase.payload)
			frames := gateway.SynthesizeChatFrames(payload)
			for index, frame := range frames {
				if object := stringField(decodeFrame(t, frame), "object"); object != "chat.completion.chunk" {
					t.Fatalf("frame %d is a %q, want chat.completion.chunk", index, object)
				}
			}
			terminal := decodeFrame(t, frames[len(frames)-1])
			if reason, ok := openAIFinish(terminal); !ok {
				t.Fatalf("the terminal chunk names no finish reason: %s", frames[len(frames)-1])
			} else if reason == "" {
				t.Fatalf("the terminal chunk names an empty finish reason: %s", frames[len(frames)-1])
			}
			for index, frame := range frames[:len(frames)-1] {
				if _, ok := openAIFinish(decodeFrame(t, frame)); ok {
					t.Errorf("frame %d names a finish reason before the terminal chunk: %s", index, frame)
				}
			}
			// The key travels on the terminal chunk exactly when the answer
			// carried it — carried as null included, which is a value the
			// decoder reads as no usage.
			_, carried := payload["usage"]
			_, passed := terminal["usage"]
			if carried != passed {
				t.Errorf("terminal usage passed through = %v, want %v", passed, carried)
			}
		})
	}
}

// TestSynthesizeFramesHandleUnrepresentableStampsAndInputs pins the guards on
// the two fields a provider's own JSON cannot fill abnormally but a hand-built
// map can: a timestamp that is not a positive finite number is no stamp at all,
// so the clock takes its place, and a tool_use input that JSON cannot carry
// streams as the empty object an absent input gets — the source's own
// `JSON.stringify(input ?? {})` fallback.
func TestSynthesizeFramesHandleUnrepresentableStampsAndInputs(t *testing.T) {
	stamps := []struct {
		name    string
		created any
	}{
		{"garbled number", json.Number("1700000000potato")},
		{"infinite", math.Inf(1)},
		{"not a number", math.NaN()},
	}
	for _, stamp := range stamps {
		t.Run(stamp.name, func(t *testing.T) {
			before := time.Now().Unix()
			frames := gateway.SynthesizeChatFrames(map[string]any{"id": "stamp-1", "created": stamp.created})
			after := time.Now().Unix()
			created := numberField(decodeFrame(t, frames[len(frames)-1]), "created")
			if created < float64(before) || created > float64(after) {
				t.Errorf("created = %v, want the clock between %d and %d", created, before, after)
			}
		})
	}

	frames := gateway.SynthesizeAnthropicFrames(map[string]any{
		"id": "input-1",
		"content": []any{map[string]any{
			"type":  "tool_use",
			"id":    "toolu_1",
			"name":  "read",
			"input": func() {},
		}},
	})
	delta, _ := decodeFrame(t, frames[2])["delta"].(map[string]any)
	if partial := stringField(delta, "partial_json"); partial != "{}" {
		t.Errorf("partial_json = %q, want the empty object an absent input gets", partial)
	}
}

// TestSynthesizeChatFramesComposeIntoAnSseBody proves the representation the
// relay depends on: emitted verbatim as `data:` lines, the payloads are one SSE
// body — with no `[DONE]` the source never emits — that the ported frame reader
// collects whole, usage and terminal finish reason included.
func TestSynthesizeChatFramesComposeIntoAnSseBody(t *testing.T) {
	var full frameCase
	for _, testCase := range chatFixture {
		if testCase.name == "chat_full" {
			full = testCase
		}
	}
	payload := framePayload(t, full.payload)
	frames := gateway.SynthesizeChatFrames(payload)

	var body strings.Builder
	for _, frame := range frames {
		body.WriteString("data: " + frame + "\n\n")
	}
	collected, done := collectOpenAIFrames(t, body.String())
	if done {
		t.Fatal("the body carries a [DONE] sentinel the source emits none of")
	}
	if len(collected) != len(frames) {
		t.Fatalf("the reader collected %d frames, want %d", len(collected), len(frames))
	}
	if finish, ok := findTerminalFinish(collected); !ok || finish != "tool_calls" {
		t.Errorf("the terminal finish reason reads as %q (present %v), want tool_calls", finish, ok)
	}
	if usage := openAIUsage(collected[len(collected)-1]); !reflect.DeepEqual(usage, payload["usage"]) {
		t.Errorf("the usage reaching the client is %v, want the answer's %v", usage, payload["usage"])
	}
}

// TestSynthesizeAnthropicFrames pins the messages wire against the reference,
// and the shape of the event sequence: it ends on `message_stop` with the
// `message_delta` that names the stop reason in front of it, and every content
// block opens and closes exactly once at its own index — a decoder assembles
// blocks by index, so an unclosed one swallows the rest of the turn.
func TestSynthesizeAnthropicFrames(t *testing.T) {
	runFrameTable(t, anthropicFixture, gateway.SynthesizeAnthropicFrames)

	for _, testCase := range anthropicFixture {
		t.Run(testCase.name, func(t *testing.T) {
			frames := gateway.SynthesizeAnthropicFrames(framePayload(t, testCase.payload))
			opened := map[float64]int{}
			closed := map[float64]int{}
			for index, frame := range frames {
				event := decodeFrame(t, frame)
				if eventType := stringField(event, "type"); eventType == "" {
					t.Fatalf("frame %d names no Anthropic event: %s", index, frame)
				}
				switch stringField(event, "type") {
				case "content_block_start":
					opened[numberField(event, "index")]++
				case "content_block_stop":
					closed[numberField(event, "index")]++
				}
			}
			if !reflect.DeepEqual(opened, closed) {
				t.Errorf("blocks opened %v but closed %v", opened, closed)
			}
			if last := stringField(decodeFrame(t, frames[len(frames)-1]), "type"); last != "message_stop" {
				t.Fatalf("the sequence ends on %q, want message_stop", last)
			}
			if before := stringField(decodeFrame(t, frames[len(frames)-2]), "type"); before != "message_delta" {
				t.Errorf("the frame before message_stop is %q, want message_delta", before)
			}
		})
	}
}

// TestSynthesizeResponsesFrames pins the responses wire against the reference,
// and the shape of the sequence: every frame names a `response.*` event, the
// terminal `response.completed` carries the whole answer with its model label,
// and every delta points at the output item it came from.
func TestSynthesizeResponsesFrames(t *testing.T) {
	runFrameTable(t, responsesFixture, gateway.SynthesizeResponsesFrames)

	for _, testCase := range responsesFixture {
		t.Run(testCase.name, func(t *testing.T) {
			payload := framePayload(t, testCase.payload)
			frames := gateway.SynthesizeResponsesFrames(payload)
			for index, frame := range frames {
				if eventType := stringField(decodeFrame(t, frame), "type"); !strings.HasPrefix(eventType, "response.") {
					t.Fatalf("frame %d names %q, want a Responses event", index, eventType)
				}
			}
			output, _ := payload["output"].([]any)
			for _, frame := range frames {
				event := decodeFrame(t, frame)
				itemID, namesItem := event["item_id"].(string)
				if !namesItem {
					continue
				}
				position := int(numberField(event, "output_index"))
				if position < 0 || position >= len(output) {
					t.Fatalf("frame points at output %d, which the answer has no item for", position)
				}
				item, _ := output[position].(map[string]any)
				if want := strings.TrimSpace(stringField(item, "id")); itemID != want {
					t.Errorf("frame names item %q, want %q", itemID, want)
				}
			}
			terminal := decodeFrame(t, frames[len(frames)-1])
			if eventType := stringField(terminal, "type"); eventType != "response.completed" {
				t.Fatalf("the sequence ends on %q, want response.completed", eventType)
			}
			response, _ := terminal["response"].(map[string]any)
			want := make(map[string]any, len(payload)+1)
			for key, value := range payload {
				want[key] = value
			}
			want["model"] = strings.TrimSpace(stringField(payload, "model"))
			if !reflect.DeepEqual(response, want) {
				t.Errorf("the completed frame carries %v, want the answer %v", response, want)
			}
		})
	}
}

// TestSynthesizeFramesTerminalForMinimalPayloads is the criterion this slice
// exists for, on the emptiest answers each wire can get: nil and an empty map
// still produce the wire's own end-of-turn frame, so a finished turn cannot
// read as a stream the provider cut.
func TestSynthesizeFramesTerminalForMinimalPayloads(t *testing.T) {
	for _, payload := range []map[string]any{nil, {}} {
		chat := gateway.SynthesizeChatFrames(payload)
		terminal := decodeFrame(t, chat[len(chat)-1])
		if reason, ok := openAIFinish(terminal); !ok || reason != "stop" {
			t.Errorf("chat terminal finish reason = %q (present %v), want stop", reason, ok)
		}
		if len(chat) != 1 {
			t.Errorf("chat frames = %d, want only the terminal chunk", len(chat))
		}

		events := gateway.SynthesizeAnthropicFrames(payload)
		if len(events) != 3 {
			t.Errorf("messages frames = %d, want message_start, message_delta, message_stop", len(events))
		}
		if eventType := stringField(decodeFrame(t, events[len(events)-1]), "type"); eventType != "message_stop" {
			t.Errorf("messages terminal = %q, want message_stop", eventType)
		}
		messageDelta := decodeFrame(t, events[len(events)-2])
		inner, _ := messageDelta["delta"].(map[string]any)
		if reason := stringField(inner, "stop_reason"); reason != "end_turn" {
			t.Errorf("messages stop reason = %q, want end_turn", reason)
		}

		responses := gateway.SynthesizeResponsesFrames(payload)
		if eventType := stringField(decodeFrame(t, responses[len(responses)-1]), "type"); eventType != "response.completed" {
			t.Errorf("responses terminal = %q, want response.completed", eventType)
		}
	}
}

// TestSynthesizeChatFramesCreatedFallsBackToTheClock covers the one frame field
// that cannot be pinned byte-for-byte: `created`, which the source takes from
// the answer when that answer named a positive number and from the clock
// otherwise — zero, a negative, a string and null all included, exactly as
// `number(value) ?? Math.floor(Date.now()/1000)` reads them.
func TestSynthesizeChatFramesCreatedFallsBackToTheClock(t *testing.T) {
	answers := []struct {
		name    string
		payload string
	}{
		{"absent", `{"id":"c","choices":[{"index":0,"message":{}}]}`},
		{"zero", `{"id":"c","created":0,"choices":[{"index":0,"message":{}}]}`},
		{"negative", `{"id":"c","created":-5,"choices":[{"index":0,"message":{}}]}`},
		{"string", `{"id":"c","created":"1700000000","choices":[{"index":0,"message":{}}]}`},
		{"null", `{"id":"c","created":null,"choices":[{"index":0,"message":{}}]}`},
	}
	for _, answer := range answers {
		t.Run(answer.name, func(t *testing.T) {
			before := time.Now().Unix()
			frames := gateway.SynthesizeChatFrames(framePayload(t, answer.payload))
			after := time.Now().Unix()
			created := numberField(decodeFrame(t, frames[len(frames)-1]), "created")
			if created < float64(before) || created > float64(after) {
				t.Errorf("created = %v, want the clock between %d and %d", created, before, after)
			}
		})
	}

	// A positive stamp is passed on truncated to whole seconds, the source's
	// `Math.trunc` — and a stamp of exactly zero is not a stamp at all, which
	// the table above already holds to the clock.
	stamped := gateway.SynthesizeChatFrames(framePayload(t,
		`{"id":"c","created":1700000000.9,"choices":[{"index":0,"message":{}}]}`))
	if created := numberField(decodeFrame(t, stamped[len(stamped)-1]), "created"); created != 1700000000 {
		t.Errorf("created = %v, want the answer's own 1700000000", created)
	}
}

// TestSynthesizeFramesFromAPrecisionDecode re-reads every fixture with
// json.Number in place of float64 — the way a relay that keeps the provider's
// numbers as they were written decodes an answer — and requires the same frames:
// the stamps the frames carry are truncated to whole seconds either way, and
// every value passed through keeps its own text.
func TestSynthesizeFramesFromAPrecisionDecode(t *testing.T) {
	wires := []struct {
		name       string
		cases      []frameCase
		synthesize func(map[string]any) []string
	}{
		{"chat", chatFixture, gateway.SynthesizeChatFrames},
		{"messages", anthropicFixture, gateway.SynthesizeAnthropicFrames},
		{"responses", responsesFixture, gateway.SynthesizeResponsesFrames},
	}
	for _, wire := range wires {
		for _, testCase := range wire.cases {
			t.Run(wire.name+"/"+testCase.name, func(t *testing.T) {
				decoder := json.NewDecoder(strings.NewReader(testCase.payload))
				decoder.UseNumber()
				var payload map[string]any
				if err := decoder.Decode(&payload); err != nil {
					t.Fatalf("fixture payload does not decode: %v: %q", err, testCase.payload)
				}
				frames := wire.synthesize(payload)
				assertFrames(t, testCase.clock, frames, testCase.frames)
			})
		}
	}
}

// TestSynthesizeFramesLeaveHTMLAlone pins the escape the encoder is asked to
// skip: JSON.stringify escapes none of `<`, `>`, `&`, so neither does this port
// — and the frame still decodes to the answer's own text.
func TestSynthesizeFramesLeaveHTMLAlone(t *testing.T) {
	frames := gateway.SynthesizeChatFrames(map[string]any{
		"id": "html-1", "created": float64(1700000000),
		"choices": []any{map[string]any{
			"index":         float64(0),
			"message":       map[string]any{"content": `<b>&"quoted"</b>`},
			"finish_reason": "stop",
		}},
	})
	if !strings.Contains(frames[0], `"content":"<b>&\"quoted\"</b>"`) {
		t.Errorf("the delta was escaped: %s", frames[0])
	}
}

// TestSynthesizeFramesEscapeLineSeparators pins the port's one encoding
// deviation: U+2028 and U+2029 are escaped here, where JSON.stringify leaves
// them raw. The bytes differ; the payload the frame decodes to does not.
func TestSynthesizeFramesEscapeLineSeparators(t *testing.T) {
	answer := "x\u2028y\u2029z"
	frames := gateway.SynthesizeChatFrames(map[string]any{
		"id": "line-1", "created": float64(1700000000), "model": "line",
		"choices": []any{map[string]any{
			"index":         float64(0),
			"message":       map[string]any{"content": answer},
			"finish_reason": "stop",
		}},
	})
	want := `{"choices":[{"delta":{"content":"x\u2028y\u2029z","role":"assistant"},"finish_reason":null,"index":0}],"created":1700000000,"id":"line-1","model":"line","object":"chat.completion.chunk"}`
	if frames[0] != want {
		t.Errorf("frame 0\n got %s\nwant %s", strconv.Quote(frames[0]), strconv.Quote(want))
	}
	choices, _ := decodeFrame(t, frames[0])["choices"].([]any)
	choice, _ := choices[0].(map[string]any)
	delta, _ := choice["delta"].(map[string]any)
	if content := stringField(delta, "content"); content != answer {
		t.Errorf("the delta decodes to %q, want %q", content, answer)
	}
}

// TestSynthesizeFramesRequireJSONPayloads pins the documented edge of the
// contract: a synthesizer's input is an answer decoded from JSON, and a
// hand-built map holding a value JSON cannot carry has its frame dropped rather
// than reported. The decoded path cannot reach it — every JSON value encodes —
// so this pins the shape of a caller error, while the frames of every answer a
// provider can actually send are pinned by the tables above.
func TestSynthesizeFramesRequireJSONPayloads(t *testing.T) {
	payload := map[string]any{
		"id": "bad-1", "created": float64(1700000000), "model": "bad",
		"choices": []any{map[string]any{
			"index":         float64(0),
			"message":       map[string]any{"content": "kept"},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": func() {}},
	}
	frames := gateway.SynthesizeChatFrames(payload)
	if len(frames) != 1 {
		t.Fatalf("frames = %d, want the delta alone: the terminal chunk carries the unencodable usage", len(frames))
	}
	if delta := decodeFrame(t, frames[0]); stringField(delta, "object") != "chat.completion.chunk" {
		t.Fatalf("frame 0 is not a chat chunk: %s", frames[0])
	}
}
