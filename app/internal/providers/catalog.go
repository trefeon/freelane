// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Catalog rows and the two text-hygiene helpers of the aggregate lane: reading
// a model listing into ids, and scrubbing a credential out of anything that
// may reach a message.
package providers

import (
	"fmt"
	"strings"
)

// The defaults the aggregate lane fills in where the registry states no
// capacity — the reference's DEFAULT_CONTEXT_WINDOW / DEFAULT_MAX_OUTPUT.
const (
	DefaultContextWindow int64 = 131072
	DefaultMaxOutput     int64 = 32768
)

// CatalogRow is one model row built from the registry's own list, shaped like
// the reference's entryOf output: the composed id, a display name, the wire,
// the capacities with the lane's defaults applied, and the lane's own reading
// of the registry's tri-state capability flags.
type CatalogRow struct {
	ID            string // composed "provider/model" id
	Name          string // "<provider name> <model name>"
	ProviderID    string
	ModelID       string
	Format        Format
	Vision        bool  // true only when the registry states vision
	Reasoning     bool  // true unless the registry states there is none
	ContextWindow int64 // the registry's reading, or DefaultContextWindow
	MaxOutput     int64 // min(DefaultMaxOutput, ContextWindow)
}

// CatalogRows builds the catalog rows for one provider from the registry's own
// model list. Rows exist only for a provider AuthUsable admits — the reference
// gates with authUsable before it builds rows (buildAggregateCatalog) — so an
// oauth/adc provider, or an apiKey provider without a key, contributes none.
// The settings layer (enabled flags, a user's model list, the discovered
// cache) and with it the `source` of a row are a later slice; today the
// registry's static list is the only source, and apiKey is otherwise unused
// here.
//
// Two deliberate divergences from the reference, both marked: the id is
// composed directly from p.ID and the model id rather than through the
// registry lookup (identity for every record CatalogRows can see, and this
// keeps hand-built Providers working), and a nameless model falls back to its
// bare id — the registry's own tripwires guarantee every row a name, and the
// plugin's displayModelName formatter is out of this port's scope.
func CatalogRows(p Provider, apiKey string) []CatalogRow {
	if !AuthUsable(p, apiKey) {
		return nil
	}
	rows := make([]CatalogRow, 0, len(p.Models))
	for _, m := range p.Models {
		contextWindow := DefaultContextWindow
		if m.ContextWindow != nil && *m.ContextWindow > 0 {
			contextWindow = *m.ContextWindow
		}
		label := trimmed(m.Name)
		if label == "" {
			label = m.ID
		}
		rows = append(rows, CatalogRow{
			ID:            p.ID + "/" + m.ID,
			Name:          p.Name + " " + label,
			ProviderID:    p.ID,
			ModelID:       m.ID,
			Format:        p.Format,
			Vision:        m.Vision != nil && *m.Vision,
			Reasoning:     m.Reasoning == nil || *m.Reasoning,
			ContextWindow: contextWindow,
			MaxOutput:     min(DefaultMaxOutput, contextWindow),
		})
	}
	return rows
}

// ModelIDsFrom reads a model-listing document into ids, or nil when the shape
// is not a listing at all — the reference's null.
//
// Tolerant on purpose: the registry's endpoints speak several dialects — the
// OpenAI `{data:[{id}]}`, Cohere's and Ollama's `{models:[{name}]}`,
// DeepInfra's `[{model_name}]` — and a row's id is the first of those fields
// it actually carries. Ids are trimmed, emptied rows dropped, duplicates
// folded to their first occurrence, order preserved.
func ModelIDsFrom(decoded any) []string {
	rows, ok := listingRows(decoded)
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		id := rowModelID(row)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// listingRows finds the row array of a listing document: the document itself
// when it is an array, else its `data` or `models` array, in that order. Only
// arrays count, mirroring the reference — a non-array `data` falls through to
// `models`. The []string cases admit a Go caller's own slice alongside the
// []any a JSON decode produces.
func listingRows(decoded any) ([]any, bool) {
	switch v := decoded.(type) {
	case []any:
		return v, true
	case []string:
		return stringsToAny(v), true
	case map[string]any:
		if rows, ok := asRowArray(v["data"]); ok {
			return rows, true
		}
		if rows, ok := asRowArray(v["models"]); ok {
			return rows, true
		}
	}
	return nil, false
}

// asRowArray narrows one field to a row array.
func asRowArray(value any) ([]any, bool) {
	switch v := value.(type) {
	case []any:
		return v, true
	case []string:
		return stringsToAny(v), true
	}
	return nil, false
}

func stringsToAny(values []string) []any {
	out := make([]any, len(values))
	for i, s := range values {
		out[i] = s
	}
	return out
}

// rowModelID reads one listing row's id: a bare string row is itself; an
// object row is the first non-empty string of id, name, model, model_name.
func rowModelID(row any) string {
	switch v := row.(type) {
	case string:
		return trimmed(v)
	case map[string]any:
		for _, field := range []string{"id", "name", "model", "model_name"} {
			if s, ok := v[field].(string); ok {
				if id := trimmed(s); id != "" {
					return id
				}
			}
		}
	}
	return ""
}

// redactedMarker replaces a credential wherever it appears.
const redactedMarker = "[redacted]"

// Redact removes a credential from anything that may reach a message: the raw
// key and its JSON-escaped spelling, because the text may already be
// JSON-encoded when it is redacted (a key containing a quote or a backslash
// appears escaped there and a raw-substring search would walk past it). The
// key is trimmed first; an empty key leaves the text untouched.
func Redact(s, apiKey string) string {
	key := trimmed(apiKey)
	if key == "" {
		return s
	}
	s = strings.ReplaceAll(s, key, redactedMarker)
	if escaped := jsonEscaped(key); escaped != key {
		s = strings.ReplaceAll(s, escaped, redactedMarker)
	}
	return s
}

// jsonEscaped returns the spelling JSON.stringify would give text, without the
// surrounding quotes: `"` and `\` escaped, C0 controls via their short forms
// (or \u00XX), every other byte as written. Hand-rolled rather than
// json.Marshal so HTML-significant characters (`<`, `>`, `&`) and U+2028 /
// U+2029 stay exactly where the reference leaves them.
func jsonEscaped(text string) string {
	needs := false
	for i := range len(text) {
		if c := text[i]; c == '"' || c == '\\' || c < 0x20 {
			needs = true
			break
		}
	}
	if !needs {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + 8)
	for i := range len(text) {
		switch c := text[i]; {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
