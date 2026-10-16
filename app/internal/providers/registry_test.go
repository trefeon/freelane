package providers_test

// Offline tripwires for the aggregate lane's provider registry, mirroring the
// reference's scripts/registry-test.mjs.
//
// The registry is data plus a thin loader, and both failure modes are silent:
// a record that loses a field (or a whole provider) degrades the picker
// without erroring, and a composite id that stops round-tripping breaks
// routing only at the moment a request is sent. So the checks below are shape,
// uniqueness, round-trip and exact-count assertions — no network, no fixtures.

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"freelane/app/internal/providers"
)

// Tripwires, not preferences: bump them together with a deliberate data change
// so an accidental truncation of registry.json cannot pass as a smaller
// catalog.
const (
	expectedProviders = 76
	expectedModels    = 504
)

var (
	expectedByCategory = map[providers.Category]int{
		providers.CategoryAPIKey:   60,
		providers.CategoryFree:     1,
		providers.CategoryFreeTier: 10,
		providers.CategoryLocal:    3,
		providers.CategoryOAuth:    2,
	}
	categoryOrder = []providers.Category{
		providers.CategoryAPIKey,
		providers.CategoryFree,
		providers.CategoryFreeTier,
		providers.CategoryLocal,
		providers.CategoryOAuth,
	}
)

func mustByID(t *testing.T, id string) providers.Provider {
	t.Helper()
	p, ok := providers.ByID(id)
	if !ok {
		t.Fatalf("ByID(%q): not found", id)
	}
	return p
}

func TestRegistryCounts(t *testing.T) {
	all := providers.All()
	if len(all) != expectedProviders {
		t.Fatalf("provider count = %d, want %d", len(all), expectedProviders)
	}
	byCategory := map[providers.Category]int{}
	total := 0
	for _, p := range all {
		byCategory[p.Category]++
		total += len(p.Models)
	}
	if !reflect.DeepEqual(byCategory, expectedByCategory) {
		t.Errorf("category split = %v, want %v", byCategory, expectedByCategory)
	}
	if total != expectedModels {
		t.Errorf("model count = %d, want %d", total, expectedModels)
	}
}

func TestRecordShape(t *testing.T) {
	validFormat := map[providers.Format]bool{
		providers.FormatOpenAIChat:        true,
		providers.FormatOpenAIResponses:   true,
		providers.FormatAnthropicMessages: true,
	}
	validAuth := map[providers.AuthKind]bool{
		providers.AuthAPIKey: true,
		providers.AuthNone:   true,
		providers.AuthOAuth:  true,
		providers.AuthADC:    true,
	}
	validCategory := map[providers.Category]bool{}
	for _, c := range categoryOrder {
		validCategory[c] = true
	}
	for _, p := range providers.All() {
		if strings.TrimSpace(p.ID) == "" {
			t.Errorf("id must be non-empty")
		}
		if strings.Contains(p.ID, "/") {
			t.Errorf("%s: a provider id must not contain %q", p.ID, "/")
		}
		if strings.TrimSpace(p.Name) == "" {
			t.Errorf("%s: name must be non-empty", p.ID)
		}
		if !validCategory[p.Category] {
			t.Errorf("%s: category %q", p.ID, p.Category)
		}
		if !validAuth[p.Auth.Kind] {
			t.Errorf("%s: auth kind %q", p.ID, p.Auth.Kind)
		}
		if p.BaseURL != "" && strings.TrimSpace(p.BaseURL) == "" {
			t.Errorf("%s: baseUrl must be null or non-empty", p.ID)
		}
		if !validFormat[p.Format] {
			t.Errorf("%s: format %q", p.ID, p.Format)
		}
		if p.Models == nil {
			t.Errorf("%s: models must be a list", p.ID)
		}
		if strings.TrimSpace(p.Notes) == "" {
			t.Errorf("%s: notes must be non-empty", p.ID)
		}
		if strings.TrimSpace(p.Website) == "" {
			t.Errorf("%s: website must be non-empty", p.ID)
		}
		if p.Source != "fcc" && p.Source != "9router" {
			t.Errorf("%s: source %q", p.ID, p.Source)
		}
		if p.Local != (p.Category == providers.CategoryLocal) {
			t.Errorf("%s: local must track category %q", p.ID, "local")
		}
	}
}

func TestModelRowsCompleteAndUnique(t *testing.T) {
	for _, p := range providers.All() {
		seen := map[string]bool{}
		for _, m := range p.Models {
			if strings.TrimSpace(m.ID) == "" {
				t.Errorf("%s: model id must be non-empty", p.ID)
			}
			if strings.TrimSpace(m.Name) == "" {
				t.Errorf("%s/%s: name must be non-empty", p.ID, m.ID)
			}
			// Stricter than the reference's plain finiteness check: the data
			// contract is a positive capacity, and number() would read 0 as no
			// reading at all.
			if m.ContextWindow != nil && *m.ContextWindow <= 0 {
				t.Errorf("%s/%s: contextWindow %d must be positive", p.ID, m.ID, *m.ContextWindow)
			}
			if seen[m.ID] {
				t.Errorf("%s: duplicate model id %q", p.ID, m.ID)
			}
			seen[m.ID] = true
		}
	}
}

func TestOptionalFieldsWellFormed(t *testing.T) {
	envPattern := regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	for _, p := range providers.All() {
		if p.FreeModelsHint != nil {
			if len(p.FreeModelsHint) == 0 {
				t.Errorf("%s: freeModelsHint must be non-empty when present", p.ID)
			}
			ids := map[string]bool{}
			for _, m := range p.Models {
				ids[m.ID] = true
			}
			for _, hint := range p.FreeModelsHint {
				if strings.TrimSpace(hint) == "" {
					t.Errorf("%s: freeModelsHint entry must be non-empty", p.ID)
				}
				if !ids[hint] {
					t.Errorf("%s: freeModelsHint %q is not in models", p.ID, hint)
				}
			}
		}
		if p.BaseURLOverrideEnv != "" && !envPattern.MatchString(p.BaseURLOverrideEnv) {
			t.Errorf("%s: baseUrlOverrideEnv %q", p.ID, p.BaseURLOverrideEnv)
		}
		if p.Headers != nil {
			for name, value := range p.Headers {
				if strings.TrimSpace(name) == "" || strings.TrimSpace(value) == "" {
					t.Errorf("%s: header %q must be non-empty", p.ID, name)
				}
			}
		}
	}
}

func TestIDsUniqueAndSorted(t *testing.T) {
	all := providers.All()
	ids := make([]string, len(all))
	category := make(map[string]providers.Category, len(all))
	for i, p := range all {
		ids[i] = p.ID
		category[p.ID] = p.Category
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate provider id %q", id)
		}
		seen[id] = true
	}
	rank := map[providers.Category]int{}
	for i, c := range categoryOrder {
		rank[c] = i
	}
	sorted := append([]string(nil), ids...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, rj := rank[category[sorted[i]]], rank[category[sorted[j]]]
		if ri != rj {
			return ri < rj
		}
		return sorted[i] < sorted[j]
	})
	if !reflect.DeepEqual(ids, sorted) {
		t.Errorf("registry.json is not sorted by category then id")
	}
}

func TestZeroModelWhitelist(t *testing.T) {
	// Azure deployments are user-named and the three local servers list
	// whatever the user loaded or pulled, so those four carry no ids by design.
	allowed := map[string]bool{"azure_openai": true, "llamacpp": true, "lmstudio": true, "ollama": true}
	for _, p := range providers.All() {
		if allowed[p.ID] {
			continue
		}
		if len(p.Models) == 0 {
			t.Errorf("%s: empty model list", p.ID)
		}
	}
}

func TestBaseURLHygiene(t *testing.T) {
	for _, p := range providers.All() {
		if p.BaseURL != "" {
			if !strings.HasPrefix(p.BaseURL, "http://") && !strings.HasPrefix(p.BaseURL, "https://") {
				t.Errorf("%s: baseUrl scheme %q", p.ID, p.BaseURL)
			}
			if strings.HasSuffix(p.BaseURL, "/") {
				t.Errorf("%s: trailing slash on baseUrl %q", p.ID, p.BaseURL)
			}
			if rest := p.BaseURL[strings.Index(p.BaseURL, "://")+3:]; strings.Contains(rest, "//") {
				t.Errorf("%s: double slash in baseUrl %q", p.ID, p.BaseURL)
			}
		}
		if declared := strings.TrimSpace(p.ModelsURL); declared != "" {
			url, ok := providers.ModelsURL(p, "")
			if !ok || url != declared {
				t.Errorf("%s: ModelsURL = %q ok=%v, want declared %q", p.ID, url, ok, declared)
			}
			if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
				t.Errorf("%s: modelsUrl scheme %q", p.ID, url)
			}
			if rest := url[strings.Index(url, "://")+3:]; strings.Contains(rest, "//") {
				t.Errorf("%s: double slash in modelsUrl %q", p.ID, url)
			}
		}
	}
}

func TestCredentialShape(t *testing.T) {
	for _, p := range providers.All() {
		if p.Category == providers.CategoryLocal || p.Auth.Kind == providers.AuthNone {
			if strings.TrimSpace(p.BaseURL) == "" {
				t.Errorf("%s: baseUrl is required", p.ID)
			}
			if p.Auth.Env != "" {
				t.Errorf("%s: env must be empty for keyless/local rows", p.ID)
			}
		}
		if p.Auth.Kind == providers.AuthAPIKey {
			if strings.TrimSpace(p.Auth.Env) == "" {
				t.Errorf("%s: auth.env is required", p.ID)
			}
			if strings.TrimSpace(p.Auth.URL) == "" {
				t.Errorf("%s: auth.url is required", p.ID)
			}
		}
		if p.Auth.Kind == providers.AuthOAuth || p.Auth.Kind == providers.AuthADC {
			if p.Auth.Env != "" {
				t.Errorf("%s: env must be empty for %s rows", p.ID, p.Auth.Kind)
			}
			if strings.TrimSpace(p.Auth.URL) == "" {
				t.Errorf("%s: auth.url is required", p.ID)
			}
		}
	}
}

func TestCompositeRoundTrip(t *testing.T) {
	for _, p := range providers.All() {
		if got := providers.ComposeModelID(p.ID, "some-model"); got != p.ID+"/some-model" {
			t.Errorf("%s: compose = %q, want %q", p.ID, got, p.ID+"/some-model")
		}
		for _, m := range p.Models {
			composite := providers.ComposeModelID(p.ID, m.ID)
			if composite != p.ID+"/"+m.ID {
				t.Errorf("%s/%s: compose = %q", p.ID, m.ID, composite)
			}
			providerID, modelID, ok := providers.ParseModelID(composite)
			if !ok || providerID != p.ID || modelID != m.ID {
				t.Errorf("%s/%s: parse(%q) = %q/%q ok=%v", p.ID, m.ID, composite, providerID, modelID, ok)
			}
		}
	}
}

func TestParseRefusals(t *testing.T) {
	for _, text := range []string{
		"unknown/x",
		"nvidia-nim/x",
		"mimo-v2.6-flash-free",
		"deepseek-ai/deepseek-v4.1-flash",
		"combo:x",
		"openai/",
		"/gpt-5",
		"",
		"   ",
	} {
		if providerID, modelID, ok := providers.ParseModelID(text); ok {
			t.Errorf("ParseModelID(%q) = %q/%q, want refusal", text, providerID, modelID)
		}
	}
	for _, pair := range [][2]string{
		{"unknown", "x"},
		{"openai", ""},
		{"openai", "   "},
	} {
		if got := providers.ComposeModelID(pair[0], pair[1]); got != "" {
			t.Errorf("ComposeModelID(%q, %q) = %q, want refusal", pair[0], pair[1], got)
		}
	}
	if got := providers.ComposeModelID(" opencode ", " x "); got != "opencode/x" {
		t.Errorf("ComposeModelID trims and canonicalizes: got %q, want %q", got, "opencode/x")
	}
}

func TestModelIDsWithSlashes(t *testing.T) {
	cases := []struct{ composite, providerID, modelID string }{
		{"openai_api/gpt-5.6-sol", "openai_api", "gpt-5.6-sol"},
		{"nvidia_nim/nvidia/nemotron-3-super-120b-a12b", "nvidia_nim", "nvidia/nemotron-3-super-120b-a12b"},
		{"cloudflare/@cf/moonshotai/kimi-k2.6", "cloudflare", "@cf/moonshotai/kimi-k2.6"},
	}
	for _, c := range cases {
		providerID, modelID, ok := providers.ParseModelID(c.composite)
		if !ok || providerID != c.providerID || modelID != c.modelID {
			t.Errorf("ParseModelID(%q) = %q/%q ok=%v", c.composite, providerID, modelID, ok)
		}
	}
}

func TestByID(t *testing.T) {
	if p, ok := providers.ByID("nvidia_nim"); !ok || p.Name != "NVIDIA NIM" {
		t.Errorf("ByID(nvidia_nim) = %q ok=%v", p.Name, ok)
	}
	if p, ok := providers.ByID(" opencode "); !ok || p.Name != "OpenCode Free" {
		t.Errorf("ByID( opencode ) = %q ok=%v", p.Name, ok)
	}
	for _, id := range []string{"no-such-provider", "", "   "} {
		if _, ok := providers.ByID(id); ok {
			t.Errorf("ByID(%q) found a record", id)
		}
	}
}

// TestAllReturnsFreshOrdering pins the copy contract: sorting or shuffling the
// slice All hands out must not move the registry for any other caller.
func TestAllReturnsFreshOrdering(t *testing.T) {
	before := providers.All()
	ids := make([]string, len(before))
	for i, p := range before {
		ids[i] = p.ID
	}
	shuffled := providers.All()
	shuffled[0], shuffled[len(shuffled)-1] = shuffled[len(shuffled)-1], shuffled[0]
	after := providers.All()
	for i, p := range after {
		if p.ID != ids[i] {
			t.Fatalf("All() order changed at %d: %q, want %q", i, p.ID, ids[i])
		}
	}
}

// ── the data file ─────────────────────────────────────────────────────────────

// disk* follow registry.json exactly, keeping null and absence apart the way
// the loader's own raw shapes do.
type diskAuth struct {
	Kind string  `json:"kind"`
	Env  *string `json:"env"`
	URL  *string `json:"url"`
}

type diskModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContextWindow *int64 `json:"contextWindow"`
	Vision        *bool  `json:"vision"`
	Reasoning     *bool  `json:"reasoning"`
}

type diskProvider struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Category           string            `json:"category"`
	BaseURL            *string           `json:"baseUrl"`
	Format             string            `json:"format"`
	Auth               diskAuth          `json:"auth"`
	Models             []diskModel       `json:"models"`
	Notes              string            `json:"notes"`
	Website            string            `json:"website"`
	Local              bool              `json:"local"`
	Source             string            `json:"source"`
	ModelsURL          *string           `json:"modelsUrl"`
	BaseURLOverrideEnv string            `json:"baseUrlOverrideEnv"`
	Headers            map[string]string `json:"headers"`
	FreeModelsHint     []string          `json:"freeModelsHint"`
}

func TestRegistryFileMatchesLoader(t *testing.T) {
	raw, err := os.ReadFile("registry.json")
	if err != nil {
		t.Fatalf("read registry.json: %v", err)
	}
	var onDisk []diskProvider
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("registry.json does not parse: %v", err)
	}
	all := providers.All()
	if len(onDisk) != len(all) {
		t.Fatalf("loader carries %d providers, registry.json has %d", len(all), len(onDisk))
	}
	for i, d := range onDisk {
		models := make([]providers.Model, len(d.Models))
		for j, m := range d.Models {
			models[j] = providers.Model{ID: m.ID, Name: m.Name, ContextWindow: m.ContextWindow, Vision: m.Vision, Reasoning: m.Reasoning}
		}
		want := providers.Provider{
			ID:                 d.ID,
			Name:               d.Name,
			Category:           providers.Category(d.Category),
			BaseURL:            derefDisk(d.BaseURL),
			Format:             providers.Format(d.Format),
			Auth:               providers.Auth{Kind: providers.AuthKind(d.Auth.Kind), Env: derefDisk(d.Auth.Env), URL: derefDisk(d.Auth.URL)},
			Models:             models,
			Notes:              d.Notes,
			Website:            d.Website,
			Local:              d.Local,
			Source:             d.Source,
			ModelsURL:          derefDisk(d.ModelsURL),
			BaseURLOverrideEnv: d.BaseURLOverrideEnv,
			Headers:            d.Headers,
			FreeModelsHint:     d.FreeModelsHint,
		}
		if got := all[i]; !reflect.DeepEqual(got, want) {
			t.Errorf("provider %d (%s): loader disagrees with registry.json\n got: %+v\nwant: %+v", i, d.ID, got, want)
		}
	}
}

func derefDisk(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
