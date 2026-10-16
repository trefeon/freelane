// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// The wire-facing half of the registry: headers, endpoints and authentication
// admission for one provider record. Everything here is pure — a record in,
// the wire fact out — so the gateway can compose a request without reaching
// the network or the settings store.
package providers

import "strings"

// chatPaths is where a completion is posted under each format's base URL, the
// reference's CHAT_PATHS. The same three suffixes are pinned by this package's
// tests, so a drift fails a test, not a turn.
var chatPaths = map[Format]string{
	FormatOpenAIChat:        "/chat/completions",
	FormatOpenAIResponses:   "/responses",
	FormatAnthropicMessages: "/messages",
}

// DefaultHeaders returns the minimal correct headers for one provider on its
// declared wire.
//
// Source-declared transport headers come first, lowercased, so the protocol
// and credential headers below always win a collision. A key is attached only
// for apiKey providers with a non-empty key: none rows must not send an
// authorization header, and oauth/adc credentials are minted by their own flow
// and injected by the caller.
//
// A zero Provider — the port's stand-in for the reference's unknown-provider
// lookup, which yields an empty object — yields an empty map.
func DefaultHeaders(p Provider, apiKey string) map[string]string {
	if p.ID == "" {
		return map[string]string{}
	}
	headers := make(map[string]string, len(p.Headers)+3)
	for name, value := range p.Headers {
		headers[strings.ToLower(name)] = value
	}
	if p.Format == FormatAnthropicMessages {
		headers["anthropic-version"] = "2023-06-01"
	}
	headers["content-type"] = "application/json"
	if key := strings.TrimSpace(apiKey); key != "" && p.Auth.Kind == AuthAPIKey {
		if p.Format == FormatAnthropicMessages {
			headers["x-api-key"] = key
		} else {
			headers["authorization"] = "Bearer " + key
		}
	}
	return headers
}

// defaultUserAgent is the reference's USER_AGENT kept verbatim: what the
// aggregate lane sends when the provider declares none of its own.
const defaultUserAgent = "dsh-our-free-model"

// UserAgent returns the user-agent one provider's requests carry: the
// source-declared value where the record declares one (kimchi pins its own),
// otherwise the lane default. Header names are matched case-insensitively, the
// way DefaultHeaders lowercases them.
func UserAgent(p Provider) string {
	for name, value := range p.Headers {
		if strings.EqualFold(name, "user-agent") {
			return value
		}
	}
	return defaultUserAgent
}

// ChatURL is the full URL one chat completion is posted to — the format's
// suffix appended to the provider's base URL — or ok=false when the provider
// has no dialable endpoint: a record whose base URL is "" (Azure OpenAI's
// endpoint is user-supplied) with no override, a base URL still carrying the
// registry's `{account_id}`-style placeholder, or no known format.
//
// A non-empty baseOverride replaces the registry base — the suffix is
// appended to the override — and both sides are trimmed of whitespace and
// trailing slashes first, so the composed URL never doubles a slash.
func ChatURL(p Provider, baseOverride string) (string, bool) {
	suffix, known := chatPaths[p.Format]
	if !known {
		return "", false
	}
	override := stripTrailingSlashes(baseOverride)
	if base := stripTrailingSlashes(p.BaseURL); base != "" {
		url := base + suffix
		if override != "" {
			url = override + suffix
		}
		if hasPlaceholder(url) {
			return "", false
		}
		return url, true
	}
	// No registry base: only a user-supplied override can name the endpoint.
	if override == "" || hasPlaceholder(override) {
		return "", false
	}
	return override + suffix, true
}

// ModelsURL is the provider's declared model-listing URL — ok=false when the
// registry declares none, because a guessed URL is worse than none — moved by
// baseOverride when, and only when, the declared listing actually lives under
// the registry base.
//
// Three providers (cohere, deepinfra, ollama_cloud) publish their listing on
// another path; rewriting a URL that never pointed at the override would
// invent one.
func ModelsURL(p Provider, baseOverride string) (string, bool) {
	declared := trimmed(p.ModelsURL)
	if declared == "" {
		return "", false
	}
	override := stripTrailingSlashes(baseOverride)
	registryBase := stripTrailingSlashes(p.BaseURL)
	if override == "" || registryBase == "" || !strings.HasPrefix(declared, registryBase) {
		return declared, true
	}
	return override + declared[len(registryBase):], true
}

// AuthUsable reports whether one provider's row can exist at all with this key
// pasted. A key is required exactly where the registry declares one is:
// keyless and local providers are complete without it, and oauth/adc — whose
// tokens are minted by their own sign-in — are never usable here, key pasted
// or not (DefaultHeaders would not even send it, so the row would be a
// guaranteed 401).
func AuthUsable(p Provider, apiKey string) bool {
	if p.Auth.Kind == AuthOAuth || p.Auth.Kind == AuthADC {
		return false
	}
	if p.Auth.Kind == AuthAPIKey {
		return strings.TrimSpace(apiKey) != ""
	}
	// None — and, defensively, any kind a hand-built record spells — is
	// complete without a key, mirroring the reference's fall-through.
	return true
}
