// Ported from backend/internal/convert/canonical_test.go (M0 slice 8).

package convert

import (
	"reflect"
	"testing"
)

func TestCanonicalToolCallParsing(t *testing.T) {
	t.Run("OpenAI tool_call", func(t *testing.T) {
		raw := map[string]any{
			"id":   "call_123",
			"type": "function",
			"function": map[string]any{
				"name":      "read_files",
				"arguments": `{"paths":["a.go","b.go"]}`,
			},
		}
		c := ParseCanonicalToolCall(raw, 0)
		if c.ID != "call_123" {
			t.Errorf("ID = %q, want call_123", c.ID)
		}
		if c.Name != "read_files" {
			t.Errorf("Name = %q, want read_files", c.Name)
		}
		if c.ParsedArgs == nil {
			t.Fatal("ParsedArgs is nil")
		}
		paths, ok := c.ParsedArgs["paths"].([]any)
		if !ok || len(paths) != 2 {
			t.Fatalf("Parsed paths = %v", c.ParsedArgs["paths"])
		}

		// Re-export to OpenAI
		oa := c.ToOpenAIToolCall()
		if oa["id"] != "call_123" {
			t.Errorf("oa id = %v", oa["id"])
		}

		// Re-export to Anthropic
		ant := c.ToAnthropicToolUse()
		if ant["type"] != "tool_use" || ant["id"] != "call_123" || ant["name"] != "read_files" {
			t.Errorf("anthropic block = %+v", ant)
		}
	})

	t.Run("Anthropic tool_use", func(t *testing.T) {
		raw := map[string]any{
			"type": "tool_use",
			"id":   "toolu_456",
			"name": "bash",
			"input": map[string]any{
				"command": "ls -la",
			},
		}
		c := ParseCanonicalToolCall(raw, 1)
		if c.ID != "toolu_456" || c.Name != "bash" {
			t.Errorf("c = %+v", c)
		}
		if c.ParsedArgs["command"] != "ls -la" {
			t.Errorf("command = %v", c.ParsedArgs["command"])
		}
	})
}

func TestNormalizeToolChoiceForModel(t *testing.T) {
	tests := []struct {
		model string
		in    any
		want  any
	}{
		{"z-ai/glm-5.3-flash", "required", "auto"},
		{"z-ai/glm-5.3-flash", map[string]any{"type": "function"}, "auto"},
		{"z-ai/glm-5.3-flash", "none", "none"},
		{"mimo/mimo-v2.5", "required", "auto"},
		{"deepseek/deepseek-v4-flash", "required", "required"},
		{"openai/gpt-6-luna", map[string]any{"type": "function"}, map[string]any{"type": "function"}},
	}

	for _, tt := range tests {
		got := NormalizeToolChoiceForModel(tt.model, tt.in)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("NormalizeToolChoiceForModel(%q, %v) = %v, want %v", tt.model, tt.in, got, tt.want)
		}
	}
}

func TestRepairGluedToolCallArguments(t *testing.T) {
	glued := `{"path":"foo.go"}{"path":"bar.go"}`
	parts := RepairGluedToolCallArguments(glued)
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts, got %d", len(parts))
	}
	if parts[0] != `{"path":"foo.go"}` || parts[1] != `{"path":"bar.go"}` {
		t.Errorf("parts = %v", parts)
	}

	single := `{"path":"foo.go"}`
	parts2 := RepairGluedToolCallArguments(single)
	if len(parts2) != 1 || parts2[0] != single {
		t.Errorf("single = %v", parts2)
	}
}
