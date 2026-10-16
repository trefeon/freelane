// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Package providers is the aggregate lane's provider registry: upstream
// providers a user reaches with their own key, or, for the keyless and local
// rows, with no account at all.
//
// The data lives in registry.json so a provider can be added, corrected or
// dropped in one diffable file; nothing in this package reaches the network,
// and a record's Source field names which of the two vetted catalogs it came
// from ("fcc" or "9router").
//
// Composite ids are `provider/model`, e.g.
// `nvidia_nim/nvidia/nemotron-3-super-120b-a12b` (model ids may themselves
// contain slashes — `openai/gpt-oss-20b` is one model). ParseModelID accepts a
// composite only when its prefix names a registry provider, which is what
// keeps the parser from claiming another lane's ids; a caller that must be
// certain an id came from the aggregate lane has to track that provenance
// itself.
//
// The records handed out by All and ByID are the parsed registry's shared
// read-only data: their model slices, header maps and pointers must not be
// mutated. registry.json itself is embedded verbatim and never edited from Go.
package providers

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// Format is one of the three wire formats the registry can name:
// "openai-chat", "openai-responses" or "anthropic-messages".
type Format string

// The three wire formats, as the registry spells them.
const (
	FormatOpenAIChat        Format = "openai-chat"
	FormatOpenAIResponses   Format = "openai-responses"
	FormatAnthropicMessages Format = "anthropic-messages"
)

// AuthKind is how a provider is made available: "apiKey", "none", "oauth" or
// "adc". None covers the keyless and local rows.
type AuthKind string

// The credential kinds, as the registry spells them.
const (
	AuthAPIKey AuthKind = "apiKey"
	AuthNone   AuthKind = "none"
	AuthOAuth  AuthKind = "oauth"
	AuthADC    AuthKind = "adc"
)

// Category is a provider group for a picker: "apikey", "free", "free-tier",
// "local" or "oauth". The values are the order registry.json sorts by
// (alphabetical, so a regenerated file diffs only where the data changed); a
// picker is free to rank them differently for display.
type Category string

// The categories, in the registry's sort order.
const (
	CategoryAPIKey   Category = "apikey"
	CategoryFree     Category = "free"
	CategoryFreeTier Category = "free-tier"
	CategoryLocal    Category = "local"
	CategoryOAuth    Category = "oauth"
)

// Model is one model the provider publishes, as the registry records it: an
// id, a display name and the capacities the source stated. ContextWindow,
// Vision and Reasoning are pointers because the registry keeps "not stated"
// (null) apart from a stated value.
type Model struct {
	ID            string
	Name          string
	ContextWindow *int64
	Vision        *bool
	Reasoning     *bool
}

// Auth is how one provider is made available. Env and URL are "" where the
// registry declares null — a keyless row names no credential env and, in
// practice, no sign-in URL.
type Auth struct {
	Kind AuthKind
	Env  string
	URL  string
}

// Provider is one registry record. BaseURL is "" where the registry declares
// none (Azure OpenAI's endpoint is user-supplied); ModelsURL is "" where no
// source declared a listing, because a guessed URL is worse than none.
type Provider struct {
	ID       string
	Name     string
	Category Category
	BaseURL  string
	Format   Format
	Auth     Auth
	Models   []Model
	Notes    string
	Website  string
	Local    bool
	Source   string // provenance of the row's data: "fcc" or "9router"

	// The remaining fields are the registry's optional ones, zero where the
	// record does not carry them.

	// ModelsURL is the declared model-listing URL.
	ModelsURL string
	// BaseURLOverrideEnv names the environment variable a deployment reads
	// its base URL from.
	BaseURLOverrideEnv string
	// Headers are transport headers the source declares for this provider.
	Headers map[string]string
	// FreeModelsHint lists the models the source marks as free-tier.
	FreeModelsHint []string
}

//go:embed registry.json
var registryJSON []byte

// The raw shapes mirror registry.json so null and absence can be kept apart
// while the exported types spell both as the zero value.
type rawAuth struct {
	Kind AuthKind `json:"kind"`
	Env  *string  `json:"env"`
	URL  *string  `json:"url"`
}

type rawModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContextWindow *int64 `json:"contextWindow"`
	Vision        *bool  `json:"vision"`
	Reasoning     *bool  `json:"reasoning"`
}

type rawProvider struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Category           Category          `json:"category"`
	BaseURL            *string           `json:"baseUrl"`
	Format             Format            `json:"format"`
	Auth               rawAuth           `json:"auth"`
	Models             []rawModel        `json:"models"`
	Notes              string            `json:"notes"`
	Website            string            `json:"website"`
	Local              bool              `json:"local"`
	Source             string            `json:"source"`
	ModelsURL          *string           `json:"modelsUrl"`
	BaseURLOverrideEnv string            `json:"baseUrlOverrideEnv"`
	Headers            map[string]string `json:"headers"`
	FreeModelsHint     []string          `json:"freeModelsHint"`
}

func (r *rawProvider) provider() Provider {
	models := make([]Model, len(r.Models))
	for i := range r.Models {
		m := &r.Models[i]
		models[i] = Model{ID: m.ID, Name: m.Name, ContextWindow: m.ContextWindow, Vision: m.Vision, Reasoning: m.Reasoning}
	}
	return Provider{
		ID:                 r.ID,
		Name:               r.Name,
		Category:           r.Category,
		BaseURL:            deref(r.BaseURL),
		Format:             r.Format,
		Auth:               Auth{Kind: r.Auth.Kind, Env: deref(r.Auth.Env), URL: deref(r.Auth.URL)},
		Models:             models,
		Notes:              r.Notes,
		Website:            r.Website,
		Local:              r.Local,
		Source:             r.Source,
		ModelsURL:          deref(r.ModelsURL),
		BaseURLOverrideEnv: r.BaseURLOverrideEnv,
		Headers:            r.Headers,
		FreeModelsHint:     r.FreeModelsHint,
	}
}

// deref reads an optional JSON string as its value, "" standing in for null.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// registry is the parsed registry.json, in the file's own order (sorted by
// category then id); byID indexes the same records.
var (
	registry []Provider
	byID     map[string]Provider
)

func init() {
	var raw []rawProvider
	if err := json.Unmarshal(registryJSON, &raw); err != nil {
		panic(fmt.Sprintf("providers: embedded registry.json does not parse: %v", err))
	}
	registry = make([]Provider, len(raw))
	byID = make(map[string]Provider, len(raw))
	for i := range raw {
		p := raw[i].provider()
		registry[i] = p
		byID[p.ID] = p
	}
}

// All returns every provider, in the registry's own order (sorted by category
// then id). The slice is a fresh copy, so a caller may sort or trim it; the
// providers' own model slices, header maps and pointers are the registry's
// shared read-only data and must not be mutated.
func All() []Provider {
	out := make([]Provider, len(registry))
	copy(out, registry)
	return out
}

// ByID returns one provider record by id, trimmed; ok is false when the id
// names no registry provider.
func ByID(id string) (Provider, bool) {
	p, ok := byID[strings.TrimSpace(id)]
	return p, ok
}

// ComposeModelID mints the aggregate lane's id for one provider/model pair:
// "provider/model", with the provider id resolved to its canonical spelling
// and the model id trimmed. It returns "" — the port of the reference's null —
// for an unknown provider or an empty model id, so a caller can never mint an
// id that ParseModelID would refuse to read back.
func ComposeModelID(providerID, modelID string) string {
	p, ok := ByID(providerID)
	model := strings.TrimSpace(modelID)
	if !ok || model == "" {
		return ""
	}
	return p.ID + "/" + model
}

// ParseModelID reads a composite id back: the prefix up to the FIRST slash
// must name a registry provider, and the trimmed remainder — the model id,
// which may itself contain slashes — must be non-empty. Failure reports
// "", "", false.
func ParseModelID(text string) (providerID, modelID string, ok bool) {
	composite := strings.TrimSpace(text)
	slash := strings.IndexByte(composite, '/')
	if slash <= 0 {
		return "", "", false
	}
	model := strings.TrimSpace(composite[slash+1:])
	if model == "" {
		return "", "", false
	}
	prefix := composite[:slash]
	if _, known := byID[prefix]; !known {
		return "", "", false
	}
	return prefix, model, true
}

// trimmed is the reference's text(): a non-empty string without surrounding
// whitespace, else "".
func trimmed(s string) string { return strings.TrimSpace(s) }

// stripTrailingSlashes is the reference's text() followed by its /\/+$/
// strip.
func stripTrailingSlashes(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }

// hasPlaceholder reports whether s carries a registry placeholder — the
// reference's /\{[^}]*\}/: a '{' with a '}' somewhere after it.
func hasPlaceholder(s string) bool {
	open := strings.IndexByte(s, '{')
	if open < 0 {
		return false
	}
	return strings.IndexByte(s[open+1:], '}') >= 0
}
