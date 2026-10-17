// Ported from backend/internal/convert/canonical.go (M0 slice 8).

package convert

import (
	"encoding/json"
	"strings"
)

// canonical.go — Universal Canonical Tool IR (Phase 2).
//
// Defines a lossless, provider-neutral AST for tool declarations, calls,
// and results across the OpenAI, Anthropic, and Responses surfaces.

// CanonicalToolDef is the provider-neutral tool definition.
type CanonicalToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Strict      bool           `json:"strict,omitempty"`
}

// CanonicalToolCall is one invocation of a tool by a model.
type CanonicalToolCall struct {
	ID         string         `json:"id"`
	Index      int            `json:"index,omitempty"`
	Name       string         `json:"name"`
	Arguments  string         `json:"arguments"`
	ParsedArgs map[string]any `json:"parsed_args,omitempty"`
}

// CanonicalToolResult is the outcome of a tool execution.
type CanonicalToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name,omitempty"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error,omitempty"`
}

// ParseCanonicalToolCall decodes a tool call from a raw wire JSON representation.
func ParseCanonicalToolCall(call map[string]any, index int) CanonicalToolCall {
	c := CanonicalToolCall{Index: index}
	if id, ok := call["id"].(string); ok {
		c.ID = id
	}
	if fn, ok := call["function"].(map[string]any); ok {
		if name, ok := fn["name"].(string); ok {
			c.Name = name
		}
		if args, ok := fn["arguments"].(string); ok {
			c.Arguments = args
			var parsed map[string]any
			if err := json.Unmarshal([]byte(args), &parsed); err == nil {
				c.ParsedArgs = parsed
			}
		}
	} else if name, ok := call["name"].(string); ok {
		c.Name = name
		if input, ok := call["input"].(map[string]any); ok {
			c.ParsedArgs = input
			if b, err := json.Marshal(input); err == nil {
				c.Arguments = string(b)
			}
		}
	}
	return c
}

// ToOpenAIToolCall renders the canonical call into an OpenAI tool_call object.
func (c CanonicalToolCall) ToOpenAIToolCall() map[string]any {
	return map[string]any{
		"id":   c.ID,
		"type": "function",
		"function": map[string]any{
			"name":      c.Name,
			"arguments": c.Arguments,
		},
	}
}

// ToAnthropicToolUse renders the canonical call into an Anthropic tool_use content block.
func (c CanonicalToolCall) ToAnthropicToolUse() map[string]any {
	var input any = c.ParsedArgs
	if c.ParsedArgs == nil {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(c.Arguments), &parsed); err == nil {
			input = parsed
		} else {
			input = map[string]any{}
		}
	}
	return map[string]any{
		"type":  "tool_use",
		"id":    c.ID,
		"name":  c.Name,
		"input": input,
	}
}

// NormalizeToolChoiceForModel enforces per-family tool_choice restrictions.
// GLM and MiMo reject non-auto tool_choice; we clamp to "auto" to prevent 400/500 refusals.
func NormalizeToolChoiceForModel(model string, toolChoice any) any {
	if toolChoice == nil {
		return nil
	}
	m := strings.ToLower(model)
	isAutoOnly := strings.Contains(m, "glm") || strings.Contains(m, "mimo")
	if !isAutoOnly {
		return toolChoice
	}
	// For auto-only models, non-auto string or object is clamped to "auto"
	switch tc := toolChoice.(type) {
	case string:
		if tc == "none" {
			return "none"
		}
		return "auto"
	case map[string]any:
		return "auto"
	default:
		return "auto"
	}
}

// RepairGluedToolCallArguments repairs malformed or glued JSON arguments emitted
// by smaller models (e.g. {"a":1}{"b":2}). If glued, returns the parts.
func RepairGluedToolCallArguments(args string) []string {
	if parts, ok := SplitConcatenatedJSONValues(args); ok && len(parts) > 1 {
		return parts
	}
	return []string{args}
}

// SplitConcatenatedJSONValues is the defensive normalizer for glued tool-call
// arguments: some models emit two complete JSON objects back to back in one
// arguments string (live: {"path":A}{"path":B} in a single call's arguments).
// The response leg otherwise decodes the first value and silently drops the
// rest, so the second operation never runs.
//
// It consumes consecutive top-level JSON values with encoding/json.Decoder
// and returns the exact source slice per value. Parts are returned only when
// two or more complete values consume the whole string ignoring whitespace;
// a single valid JSON value, empty input, and malformed/trailing-garbage
// input all return (nil, false) so the caller keeps the args untouched.
// Stdlib only; no allocation beyond the part substrings.
func SplitConcatenatedJSONValues(args string) ([]string, bool) {
	s := strings.TrimSpace(args)
	if s == "" {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(s))
	var parts []string
	start := 0
	for {
		rest := strings.TrimLeft(s[start:], " \t\r\n")
		if rest == "" {
			break
		}
		start = len(s) - len(rest)
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		end := int(dec.InputOffset())
		if end < start || end > len(s) {
			return nil, false
		}
		parts = append(parts, s[start:end])
		start = end
	}
	if len(parts) < 2 {
		return nil, false
	}
	return parts, true
}
