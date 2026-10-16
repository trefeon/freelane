package providers_test

// Wire-level tests: headers, endpoints and credential admission, mirroring the
// reference's own header/endpoint checks in scripts/registry-test.mjs plus the
// aggregate layer's override behaviour (effectiveChatUrl / effectiveModelsUrl).

import (
	"strings"
	"testing"

	"freelane/app/internal/providers"
)

func suffixFor(f providers.Format) string {
	switch f {
	case providers.FormatOpenAIChat:
		return "/chat/completions"
	case providers.FormatOpenAIResponses:
		return "/responses"
	case providers.FormatAnthropicMessages:
		return "/messages"
	}
	return ""
}

// containsPlaceholder is the reference's /\{[^}]*\}/, kept here so the
// expectation below does not borrow the implementation's own helper.
func containsPlaceholder(s string) bool {
	open := strings.IndexByte(s, '{')
	return open >= 0 && strings.IndexByte(s[open+1:], '}') >= 0
}

func TestChatURLAppendsFormatSuffix(t *testing.T) {
	seen := map[providers.Format]bool{}
	for _, p := range providers.All() {
		url, ok := providers.ChatURL(p, "")
		// A null base URL yields no endpoint, and neither does a base URL that
		// still carries a registry placeholder.
		wantOK := p.BaseURL != "" && !containsPlaceholder(p.BaseURL)
		if ok != wantOK {
			t.Errorf("%s: ChatURL ok=%v, want %v (base %q)", p.ID, ok, wantOK, p.BaseURL)
			continue
		}
		if !ok {
			continue
		}
		if want := p.BaseURL + suffixFor(p.Format); url != want {
			t.Errorf("%s: chat url = %q, want %q", p.ID, url, want)
		}
		if rest := url[strings.Index(url, "://")+3:]; strings.Contains(rest, "//") {
			t.Errorf("%s: double slash in %q", p.ID, url)
		}
		seen[p.Format] = true
	}
	for _, f := range []providers.Format{
		providers.FormatOpenAIChat,
		providers.FormatOpenAIResponses,
		providers.FormatAnthropicMessages,
	} {
		if !seen[f] {
			t.Errorf("no provider carries format %s", f)
		}
	}
}

func TestChatURLKnownRecords(t *testing.T) {
	cases := []struct{ id, want string }{
		{"openai_api", "https://api.openai.com/v1/responses"},
		{"anthropic", "https://api.anthropic.com/v1/messages"},
		{"minimax-cn", "https://api.minimaxi.com/anthropic/v1/messages"},
		{"nvidia_nim", "https://integrate.api.nvidia.com/v1/chat/completions"},
		{"openai", "https://chatgpt.com/backend-api/codex/responses"},
		{"lmstudio", "http://localhost:1234/v1/chat/completions"},
		{"ollama", "http://localhost:11434/v1/chat/completions"},
	}
	for _, c := range cases {
		url, ok := providers.ChatURL(mustByID(t, c.id), "")
		if !ok || url != c.want {
			t.Errorf("%s: ChatURL = %q ok=%v, want %q", c.id, url, ok, c.want)
		}
	}
	if _, ok := providers.ChatURL(mustByID(t, "azure_openai"), ""); ok {
		t.Error("azure_openai: a user-supplied endpoint must not be invented")
	}
	if _, ok := providers.ChatURL(providers.Provider{}, ""); ok {
		t.Error("zero Provider: no endpoint expected")
	}
}

func TestChatURLOverride(t *testing.T) {
	// The override replaces the registry base, and both sides are trimmed of
	// whitespace and trailing slashes.
	p := mustByID(t, "nvidia_nim")
	if url, ok := providers.ChatURL(p, " https://proxy.example/v1/ "); !ok || url != "https://proxy.example/v1/chat/completions" {
		t.Errorf("nvidia_nim override: %q ok=%v", url, ok)
	}
	// No registry base: the override names the deployment and only the
	// format's suffix is appended.
	azure := mustByID(t, "azure_openai")
	if url, ok := providers.ChatURL(azure, "https://acme.openai.azure.com/openai/deployments/gpt56"); !ok ||
		url != "https://acme.openai.azure.com/openai/deployments/gpt56/chat/completions" {
		t.Errorf("azure override: %q ok=%v", url, ok)
	}
	if _, ok := providers.ChatURL(azure, "   "); ok {
		t.Error("azure without a real override must stay undialable")
	}
	// A registry placeholder stops mattering once the user names a real base.
	for _, id := range []string{"vertex", "vertex-partner", "cloudflare"} {
		row := mustByID(t, id)
		if _, ok := providers.ChatURL(row, ""); ok {
			t.Errorf("%s: placeholder base must be refused", id)
		}
		want := "https://upstream.example/v1" + suffixFor(row.Format)
		if url, ok := providers.ChatURL(row, "https://upstream.example/v1"); !ok || url != want {
			t.Errorf("%s override: %q ok=%v, want %q", id, url, ok, want)
		}
	}
	// A placeholder in the override is refused like one in the registry.
	if _, ok := providers.ChatURL(mustByID(t, "vertex"), "https://upstream.example/{region}/v1"); ok {
		t.Error("placeholder override must be refused")
	}
	// A base URL with stray trailing slashes is trimmed before the suffix lands.
	stray := providers.Provider{ID: "stray", BaseURL: "https://stray.example/v1///", Format: providers.FormatOpenAIChat}
	if url, ok := providers.ChatURL(stray, ""); !ok || url != "https://stray.example/v1/chat/completions" {
		t.Errorf("stray slashes: %q ok=%v", url, ok)
	}
	// An unknown format yields nothing, override or not.
	unknown := providers.Provider{ID: "unknown-format", BaseURL: "https://x.example/v1", Format: "mistral-native"}
	if _, ok := providers.ChatURL(unknown, ""); ok {
		t.Error("unknown format must not resolve")
	}
	if _, ok := providers.ChatURL(unknown, "https://y.example/v1"); ok {
		t.Error("unknown format must not resolve even with an override")
	}
}

func TestModelsURL(t *testing.T) {
	cases := []struct{ id, want string }{
		{"nvidia_nim", "https://integrate.api.nvidia.com/v1/models"},
		{"opencode", "https://opencode.ai/zen/v1/models"},
		{"groq", "https://api.groq.com/openai/v1/models"},
	}
	for _, c := range cases {
		url, ok := providers.ModelsURL(mustByID(t, c.id), "")
		if !ok || url != c.want {
			t.Errorf("%s: ModelsURL = %q ok=%v, want %q", c.id, url, ok, c.want)
		}
	}
	if _, ok := providers.ModelsURL(mustByID(t, "anthropic"), ""); ok {
		t.Error("anthropic declares no listing; none must be invented")
	}
	if _, ok := providers.ModelsURL(providers.Provider{}, ""); ok {
		t.Error("zero Provider declares no listing")
	}
}

func TestModelsURLOverride(t *testing.T) {
	// Listings under the registry base move with the override…
	if url, ok := providers.ModelsURL(mustByID(t, "nvidia_nim"), "https://proxy.example/v1/"); !ok || url != "https://proxy.example/v1/models" {
		t.Errorf("nvidia_nim override: %q ok=%v", url, ok)
	}
	if url, ok := providers.ModelsURL(mustByID(t, "groq"), "https://proxy.example/openai/v1"); !ok || url != "https://proxy.example/openai/v1/models" {
		t.Errorf("groq override: %q ok=%v", url, ok)
	}
	// …and off-base listings (cohere, deepinfra, ollama_cloud) never are,
	// because rewriting a URL that never pointed at the override would invent
	// one.
	for _, id := range []string{"cohere", "deepinfra", "ollama_cloud"} {
		row := mustByID(t, id)
		url, ok := providers.ModelsURL(row, "https://proxy.example/v1")
		if !ok || url != row.ModelsURL {
			t.Errorf("%s: off-base listing moved to %q ok=%v, want %q", id, url, ok, row.ModelsURL)
		}
	}
}

func TestDefaultHeadersMatrix(t *testing.T) {
	for _, p := range providers.All() {
		headers := providers.DefaultHeaders(p, "k-test")
		if headers["content-type"] != "application/json" {
			t.Errorf("%s: content-type = %q", p.ID, headers["content-type"])
		}
		if p.Format == providers.FormatAnthropicMessages && headers["anthropic-version"] != "2023-06-01" {
			t.Errorf("%s: anthropic-version = %q", p.ID, headers["anthropic-version"])
		}
		if p.Auth.Kind == providers.AuthAPIKey {
			credential := headers["authorization"]
			if credential == "" {
				credential = headers["x-api-key"]
			}
			if credential == "" {
				t.Errorf("%s: no credential header", p.ID)
			}
			if p.Format == providers.FormatAnthropicMessages {
				if headers["x-api-key"] != "k-test" {
					t.Errorf("%s: x-api-key = %q", p.ID, headers["x-api-key"])
				}
				if _, bad := headers["authorization"]; bad {
					t.Errorf("%s: bearer on the Anthropic wire", p.ID)
				}
			} else if headers["authorization"] != "Bearer k-test" {
				t.Errorf("%s: authorization = %q", p.ID, headers["authorization"])
			}
		} else {
			if _, bad := headers["authorization"]; bad {
				t.Errorf("%s: unexpected bearer", p.ID)
			}
			if _, bad := headers["x-api-key"]; bad {
				t.Errorf("%s: unexpected x-api-key", p.ID)
			}
		}
	}
}

func TestDefaultHeadersSpecifics(t *testing.T) {
	nvidia := mustByID(t, "nvidia_nim")
	if _, ok := providers.DefaultHeaders(nvidia, "")["authorization"]; ok {
		t.Error("an apiKey provider without a key must not get a bearer")
	}
	if got := providers.DefaultHeaders(nvidia, " sk-live "); got["authorization"] != "Bearer sk-live" {
		t.Errorf("key must be trimmed: authorization = %q", got["authorization"])
	}
	opencode := mustByID(t, "opencode")
	if _, ok := providers.DefaultHeaders(opencode, "ignored")["authorization"]; ok {
		t.Error("a none-kind provider must not send a key, pasted or not")
	}
	if got := providers.DefaultHeaders(opencode, "")["x-opencode-client"]; got != "desktop" {
		t.Errorf("declared header lost: x-opencode-client = %q", got)
	}
	if got := providers.DefaultHeaders(mustByID(t, "minimax-cn"), "k")["anthropic-beta"]; got != "claude-code-20250219,interleaved-thinking-2025-05-14" {
		t.Errorf("anthropic-beta = %q", got)
	}
	if got := providers.DefaultHeaders(mustByID(t, "kimchi"), "k")["user-agent"]; got != "kimchi/0.1.50" {
		t.Errorf("user-agent = %q", got)
	}
	if got := providers.DefaultHeaders(providers.Provider{}, "k"); len(got) != 0 {
		t.Errorf("unknown provider headers = %v, want none", got)
	}
	for _, key := range []string{"", "   "} {
		for _, id := range []string{"nvidia_nim", "anthropic", "opencode"} {
			headers := providers.DefaultHeaders(mustByID(t, id), key)
			if _, bad := headers["authorization"]; bad {
				t.Errorf("%s: auth header with key %q", id, key)
			}
			if _, bad := headers["x-api-key"]; bad {
				t.Errorf("%s: x-api-key with key %q", id, key)
			}
		}
	}
}

// TestDefaultHeadersMergeOrder pins the collision rule: declared headers go in
// first, lowercased, so the protocol and credential headers always win one.
func TestDefaultHeadersMergeOrder(t *testing.T) {
	p := providers.Provider{
		ID:     "synthetic",
		Format: providers.FormatAnthropicMessages,
		Auth:   providers.Auth{Kind: providers.AuthAPIKey},
		Headers: map[string]string{
			"Content-Type":      "text/plain",
			"X-Api-Key":         "stale",
			"Anthropic-Version": "stale",
			"Authorization":     "provider-claim",
			"X-Custom":          "kept",
		},
	}
	headers := providers.DefaultHeaders(p, "fresh")
	if headers["content-type"] != "application/json" {
		t.Errorf("content-type = %q, want the protocol value", headers["content-type"])
	}
	if headers["x-api-key"] != "fresh" {
		t.Errorf("x-api-key = %q, want the credential value", headers["x-api-key"])
	}
	if headers["anthropic-version"] != "2023-06-01" {
		t.Errorf("anthropic-version = %q", headers["anthropic-version"])
	}
	if headers["x-custom"] != "kept" {
		t.Errorf("x-custom = %q, want the declared value", headers["x-custom"])
	}
	// The Anthropic wire's credential is x-api-key; a declared authorization is
	// left as declared, exactly like the reference (nothing overwrites it).
	if headers["authorization"] != "provider-claim" {
		t.Errorf("authorization = %q", headers["authorization"])
	}
	// On the OpenAI wires the credential IS the authorization header, so it
	// overwrites a declared one.
	bearer := providers.Provider{
		ID:      "synthetic",
		Format:  providers.FormatOpenAIChat,
		Auth:    providers.Auth{Kind: providers.AuthAPIKey},
		Headers: map[string]string{"Authorization": "stale"},
	}
	if got := providers.DefaultHeaders(bearer, "fresh")["authorization"]; got != "Bearer fresh" {
		t.Errorf("authorization = %q, want the credential value", got)
	}
	// A none-kind record keeps its declared header untouched: the reference
	// only ever overwrites what it sets itself.
	declared := providers.Provider{
		ID:      "synthetic",
		Format:  providers.FormatOpenAIChat,
		Auth:    providers.Auth{Kind: providers.AuthNone},
		Headers: map[string]string{"Authorization": "provider-claim"},
	}
	if got := providers.DefaultHeaders(declared, "fresh")["authorization"]; got != "provider-claim" {
		t.Errorf("authorization = %q, want the declared value", got)
	}
}

func TestUserAgent(t *testing.T) {
	if got := providers.UserAgent(mustByID(t, "kimchi")); got != "kimchi/0.1.50" {
		t.Errorf("kimchi keeps its own user-agent: got %q", got)
	}
	if got := providers.UserAgent(mustByID(t, "nvidia_nim")); got != "dsh-our-free-model" {
		t.Errorf("default user-agent = %q", got)
	}
	if got := providers.UserAgent(providers.Provider{Headers: map[string]string{"User-Agent": "custom/1.0"}}); got != "custom/1.0" {
		t.Errorf("header names match case-insensitively: got %q", got)
	}
	if got := providers.UserAgent(providers.Provider{}); got != "dsh-our-free-model" {
		t.Errorf("zero Provider user-agent = %q", got)
	}
}

func TestAuthUsable(t *testing.T) {
	for _, p := range providers.All() {
		switch p.Auth.Kind {
		case providers.AuthOAuth, providers.AuthADC:
			if providers.AuthUsable(p, "k") || providers.AuthUsable(p, "") {
				t.Errorf("%s: %s must never be usable here", p.ID, p.Auth.Kind)
			}
		case providers.AuthAPIKey:
			if !providers.AuthUsable(p, "k") || !providers.AuthUsable(p, " k ") {
				t.Errorf("%s: apiKey with a key must be usable", p.ID)
			}
			if providers.AuthUsable(p, "") || providers.AuthUsable(p, "   ") {
				t.Errorf("%s: apiKey needs a non-empty key", p.ID)
			}
		case providers.AuthNone:
			if !providers.AuthUsable(p, "") {
				t.Errorf("%s: keyless must be complete without a key", p.ID)
			}
		}
	}
	// The reference's fall-through: a hand-built record with no kind is
	// complete without a key.
	if !providers.AuthUsable(providers.Provider{}, "") {
		t.Error("zero Provider must fall through to usable")
	}
}
