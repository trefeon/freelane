package providers_test

// Catalog rows and text hygiene: the entryOf mapping (composed ids, display
// names, defaulted capacities), the tolerant model-listing reader and the
// credential redactor, mirroring the reference's aggregate.js behaviour.

import (
	"reflect"
	"testing"

	"freelane/app/internal/providers"
)

func findRow(t *testing.T, rows []providers.CatalogRow, modelID string) providers.CatalogRow {
	t.Helper()
	for _, row := range rows {
		if row.ModelID == modelID {
			return row
		}
	}
	t.Fatalf("no catalog row for model %q", modelID)
	return providers.CatalogRow{}
}

func TestCatalogRowsGate(t *testing.T) {
	// oauth/adc rows never exist here, key pasted or not.
	if rows := providers.CatalogRows(mustByID(t, "openai"), "k"); rows != nil {
		t.Errorf("oauth provider contributed %d rows", len(rows))
	}
	if rows := providers.CatalogRows(mustByID(t, "vertex"), "k"); rows != nil {
		t.Errorf("adc provider contributed %d rows", len(rows))
	}
	// An apiKey provider without a key is a guaranteed 401, so no rows.
	if rows := providers.CatalogRows(mustByID(t, "nvidia_nim"), ""); rows != nil {
		t.Errorf("keyless apiKey provider contributed %d rows", len(rows))
	}
	if rows := providers.CatalogRows(mustByID(t, "nvidia_nim"), "   "); rows != nil {
		t.Errorf("blank-key apiKey provider contributed %d rows", len(rows))
	}
	// A keyless provider is complete without a key.
	opencode := mustByID(t, "opencode")
	if rows := providers.CatalogRows(opencode, ""); rows == nil || len(rows) != len(opencode.Models) {
		t.Errorf("keyless provider rows = %d, want %d", len(rows), len(opencode.Models))
	}
	// Usable but model-less: an empty (not nil) list, like the reference's [].
	if rows := providers.CatalogRows(mustByID(t, "azure_openai"), "k"); rows == nil || len(rows) != 0 {
		t.Errorf("azure_openai rows = %v, want an empty list", rows)
	}
}

func TestCatalogRowsEveryRegistryProvider(t *testing.T) {
	for _, p := range providers.All() {
		key := ""
		if p.Auth.Kind == providers.AuthAPIKey {
			key = "k"
		}
		rows := providers.CatalogRows(p, key)
		if p.Auth.Kind == providers.AuthOAuth || p.Auth.Kind == providers.AuthADC {
			if rows != nil {
				t.Errorf("%s: %s rows", p.ID, p.Auth.Kind)
			}
			continue
		}
		if len(rows) != len(p.Models) {
			t.Errorf("%s: %d rows, want %d", p.ID, len(rows), len(p.Models))
			continue
		}
		for i, m := range p.Models {
			row := rows[i]
			if row.ID != p.ID+"/"+m.ID {
				t.Errorf("%s/%s: id = %q", p.ID, m.ID, row.ID)
			}
			if row.Name != p.Name+" "+m.Name {
				t.Errorf("%s/%s: name = %q, want %q", p.ID, m.ID, row.Name, p.Name+" "+m.Name)
			}
			if row.ProviderID != p.ID || row.ModelID != m.ID || row.Format != p.Format {
				t.Errorf("%s/%s: identity = %q/%q/%q", p.ID, m.ID, row.ProviderID, row.ModelID, row.Format)
			}
			contextWindow := providers.DefaultContextWindow
			if m.ContextWindow != nil && *m.ContextWindow > 0 {
				contextWindow = *m.ContextWindow
			}
			if row.ContextWindow != contextWindow {
				t.Errorf("%s/%s: contextWindow = %d, want %d", p.ID, m.ID, row.ContextWindow, contextWindow)
			}
			maxOutput := providers.DefaultMaxOutput
			if contextWindow < maxOutput {
				maxOutput = contextWindow
			}
			if row.MaxOutput != maxOutput {
				t.Errorf("%s/%s: maxOutput = %d, want %d", p.ID, m.ID, row.MaxOutput, maxOutput)
			}
			if want := m.Vision != nil && *m.Vision; row.Vision != want {
				t.Errorf("%s/%s: vision = %v, want %v", p.ID, m.ID, row.Vision, want)
			}
			if want := m.Reasoning == nil || *m.Reasoning; row.Reasoning != want {
				t.Errorf("%s/%s: reasoning = %v, want %v", p.ID, m.ID, row.Reasoning, want)
			}
		}
	}
}

func TestCatalogRowsConcrete(t *testing.T) {
	row := findRow(t, providers.CatalogRows(mustByID(t, "baidu"), "k"), "deepseek-v4-pro")
	want := providers.CatalogRow{
		ID:            "baidu/deepseek-v4-pro",
		Name:          "Baidu Qianfan DeepSeek V4 Pro",
		ProviderID:    "baidu",
		ModelID:       "deepseek-v4-pro",
		Format:        providers.FormatOpenAIChat,
		Reasoning:     true,
		ContextWindow: 1048576, // the registry's own reading
		MaxOutput:     32768,
	}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("baidu row = %+v, want %+v", row, want)
	}
	// A row the registry states no capacity for gets the lane defaults.
	row = findRow(t, providers.CatalogRows(mustByID(t, "nvidia_nim"), "k"), "minimaxai/minimax-m2.7")
	want = providers.CatalogRow{
		ID:            "nvidia_nim/minimaxai/minimax-m2.7",
		Name:          "NVIDIA NIM MiniMax M2.7",
		ProviderID:    "nvidia_nim",
		ModelID:       "minimaxai/minimax-m2.7",
		Format:        providers.FormatOpenAIChat,
		Reasoning:     true,
		ContextWindow: providers.DefaultContextWindow,
		MaxOutput:     providers.DefaultMaxOutput,
	}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("nvidia row = %+v, want %+v", row, want)
	}
}

func TestCatalogRowsSynthetic(t *testing.T) {
	yes, no := true, false
	small, zero, negative := int64(1000), int64(0), int64(-5)
	p := providers.Provider{
		ID:     "synthetic",
		Name:   "Synthetic",
		Format: providers.FormatAnthropicMessages,
		Auth:   providers.Auth{Kind: providers.AuthNone},
		Models: []providers.Model{
			{ID: "nameless", Name: "   "},
			{ID: "small", Name: "Small", ContextWindow: &small, Vision: &yes, Reasoning: &no},
			{ID: "zero", Name: "Zero", ContextWindow: &zero},
			{ID: "negative", Name: "Negative", ContextWindow: &negative},
		},
	}
	want := []providers.CatalogRow{
		{ID: "synthetic/nameless", Name: "Synthetic nameless", ProviderID: "synthetic", ModelID: "nameless", Format: providers.FormatAnthropicMessages, Reasoning: true, ContextWindow: 131072, MaxOutput: 32768},
		{ID: "synthetic/small", Name: "Synthetic Small", ProviderID: "synthetic", ModelID: "small", Format: providers.FormatAnthropicMessages, Vision: true, ContextWindow: 1000, MaxOutput: 1000},
		{ID: "synthetic/zero", Name: "Synthetic Zero", ProviderID: "synthetic", ModelID: "zero", Format: providers.FormatAnthropicMessages, Reasoning: true, ContextWindow: 131072, MaxOutput: 32768},
		{ID: "synthetic/negative", Name: "Synthetic Negative", ProviderID: "synthetic", ModelID: "negative", Format: providers.FormatAnthropicMessages, Reasoning: true, ContextWindow: 131072, MaxOutput: 32768},
	}
	got := providers.CatalogRows(p, "")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %+v, want %+v", got, want)
	}
}

func TestModelIDsFrom(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want []string
	}{
		{"array of objects", []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}}, []string{"a", "b"}},
		{"array of strings", []any{"a", "b"}, []string{"a", "b"}},
		{"data wrapper", map[string]any{"data": []any{map[string]any{"id": "x"}}}, []string{"x"}},
		{"models wrapper", map[string]any{"models": []any{map[string]any{"name": "cm"}}}, []string{"cm"}},
		{"deepinfra rows", []any{map[string]any{"model_name": "dm"}}, []string{"dm"}},
		{"model field", []any{map[string]any{"model": "mf"}}, []string{"mf"}},
		{"first field wins", []any{map[string]any{"id": "i1", "name": "n2"}}, []string{"i1"}},
		{"empty field falls through", []any{map[string]any{"id": "  ", "name": " n ", "model": "m"}}, []string{"n"}},
		{"dedupe keeps order", []any{"a", "b", "a", "b", "a"}, []string{"a", "b"}},
		{"junk rows skipped", []any{"", " ", map[string]any{"id": 42.0}, map[string]any{}, 7.0, nil, "ok"}, []string{"ok"}},
		{"non-array data falls through to models", map[string]any{"data": "x", "models": []any{"m"}}, []string{"m"}},
		{"string slice rows", []string{"sa", "sb"}, []string{"sa", "sb"}},
		{"data as string slice", map[string]any{"data": []string{"c"}}, []string{"c"}},
		{"recognized but empty", map[string]any{"data": []any{}}, []string{}},
		{"unknown object", map[string]any{"foo": 1}, nil},
		{"non-array data only", map[string]any{"data": map[string]any{}}, nil},
		{"plain string", "hello", nil},
		{"number", 42.0, nil},
		{"nil", nil, nil},
	}
	for _, c := range cases {
		if got := providers.ModelIDsFrom(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: ModelIDsFrom(%v) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
}

func TestRedact(t *testing.T) {
	cases := []struct {
		name, in, key, want string
	}{
		{"raw spelling", "unauthorized: sk-secret", "sk-secret", "unauthorized: [redacted]"},
		{"every occurrence", "sk-secret and sk-secret", "sk-secret", "[redacted] and [redacted]"},
		{"key trimmed", "x sk-secret", " sk-secret ", "x [redacted]"},
		{"escaped quote spelling", `say "a\"b" please`, `a"b`, `say "[redacted]" please`},
		{"escaped backslash spelling", `path a\\b end`, `a\b`, "path [redacted] end"},
		{"both spellings", "one a\"b two a\\\"b", `a"b`, "one [redacted] two [redacted]"},
		{"escaped newline spelling", "json says a\\nb", "a\nb", "json says [redacted]"},
		{"empty key leaves text", "clean text", "", "clean text"},
		{"blank key leaves text", "clean text", "   ", "clean text"},
		{"absent key leaves text", "clean text", "sk-other", "clean text"},
	}
	for _, c := range cases {
		if got := providers.Redact(c.in, c.key); got != c.want {
			t.Errorf("%s: Redact(%q, %q) = %q, want %q", c.name, c.in, c.key, got, c.want)
		}
	}
}
