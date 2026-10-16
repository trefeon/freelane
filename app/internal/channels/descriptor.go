// Ported from the dsh-our-free-model channel pack (MIT © 2026 Jet, gitee.com/iJetLi/deepseek-harness-codearts) — vendored in dsh-our-free-model.
//
// Descriptors are the static per-vendor contract: everything a channel port
// knows about its upstream before any credential exists. They mirror the
// per-product config objects of the reference (product.ts for the CodeBuddy
// family, one *-product.ts per remaining vendor) with the HTTP/auth surface
// thinned to the fields the relay consumes.

package channels

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Wire identifies the request/response shape a channel speaks. It is the
// frozen routing key: the reference kept this implicit in per-adapter
// serializers, and the port hoists it into the descriptor so the relay can
// pick a codec without importing the vendor.
type Wire string

const (
	// WireOpenAIChat is the OpenAI chat/completions request/response shape.
	WireOpenAIChat Wire = "openai-chat"
	// WireAnthropicMessages is the Anthropic messages shape.
	WireAnthropicMessages Wire = "anthropic-messages"
	// WireCustom is the escape hatch for vendors whose shape the shared codecs
	// cannot express (the reference's per-vendor serializers: TRAE's SOLO
	// format, CodeArts' proprietary body, …). A port declaring it must ship
	// its own conversion.
	WireCustom Wire = "custom"
)

// Effort is one reasoning-effort tier id as the vendor names it on the wire
// (e.g. "low" / "high" / "max"). Values pass through verbatim: the reference
// never normalizes tiers across vendors (it reads supportedEfforts as raw
// strings, buddy.ts:467-470), and neither does this layer.
type Effort string

// Model is one entry of a fallback model catalog. It mirrors the reference's
// BuddyFallbackModel (product.ts:33-51) plus the hidden flag TRAE used for
// upstream-internal entries (trae-product.ts:38-45 isHidden; TRAE filters
// them out of the static catalog at trae-adapter.ts:796-800).
//
// Zero values mean "the entry does not declare this", never a fabricated
// number: the reference leaves ContextWindow/MaxOutputTokens optional and its
// adapters refuse to invent values when the remote catalog is unavailable.
type Model struct {
	// ID is the model id as the upstream expects it on the wire.
	ID string
	// Name is the display name.
	Name string
	// ContextWindow is the declared context window in tokens; 0 = unknown.
	ContextWindow int64
	// MaxOutputTokens is the declared output cap in tokens; 0 = unknown.
	MaxOutputTokens int64
	// SupportsImages is true when the entry declares image input.
	SupportsImages bool
	// ReasoningEfforts are the selectable effort tiers; empty = unknown.
	ReasoningEfforts []Effort
	// DefaultReasoningEffort is the vendor-default tier; empty = unknown.
	DefaultReasoningEffort Effort
	// Hidden marks entries the vendor knows about but does not list (TRAE's
	// isHidden). They stay in the descriptor so lookups succeed; the visible
	// catalog filter is the caller's business.
	Hidden bool
}

// Descriptor is one vendor's static contract: identity, wire shape, endpoints,
// client-spoofing fields and the fallback catalog. Channel ports register one
// per vendor at boot; request paths only read.
type Descriptor struct {
	// ID is the provider id, e.g. "codearts" — the value stored in
	// Account.Provider and used in DisabledModels keys. The reference called
	// it product.id and its adapters were explicit that it must never be
	// spelled as a literal at call sites.
	ID string
	// DisplayName is the user-facing vendor name.
	DisplayName string
	// Website is the human-facing product page (status/error surfaces).
	// The reference kept the same fact scattered as consoleHost / authBase /
	// openApiBase per product.
	Website string
	// Wire is the request/response shape the relay dispatches on.
	Wire Wire
	// ChatURL is the inference endpoint. Empty = the port has not wired this
	// surface yet.
	ChatURL string
	// ModelsURL is the remote model-catalog endpoint, when the vendor has one.
	// Several vendors do not (their catalog is client-side only); empty means
	// "no remote catalog", not "not ported".
	ModelsURL string
	// BalanceURL is the credits/balance endpoint, when the vendor has one.
	BalanceURL string
	// ProductCode is the value of the vendor's product header
	// (reference: X-Product-Code, product.ts productCode).
	ProductCode string
	// ClientVersion is the client version reported in version headers
	// (reference: X-IDE-Version / X-App-Version-Code; product.ts
	// clientVersion).
	ClientVersion string
	// UserAgent is the default User-Agent when no per-model override hits.
	UserAgent string
	// UserAgentByModelPrefix overrides UserAgent for models whose id starts
	// with the key. Prefix matching is case-sensitive and first hit wins,
	// mirroring the reference's userAgentByModelFamily rules (product.ts:111
	// field; :390-395 the WorkBuddy split; :428-432 the resolver — first hit
	// wins, default UA as fallback; needed because backend attribution keys
	// on the UA's product line).
	UserAgentByModelPrefix map[string]string
	// ClientHeaders are static headers every request carries (the reference
	// spread fields like X-App-Id / X-Domain / attribution headers per
	// adapter).
	ClientHeaders map[string]string
	// FallbackModels is the client-side catalog used when the remote one is
	// unavailable or does not cover a model.
	FallbackModels []Model
	// MaxRequestBodyBytes caps the request body; 0 = unknown (never invent a
	// cap — the reference declared 64 MiB only where the vendor did).
	MaxRequestBodyBytes int64
	// RotationLimit is how many *additional* accounts one request may try
	// after the first account fails. It counts switches, i.e. the numbers the
	// reference adapters actually loop over: TRAE / CLINE / GEMINI iterate
	// `MAX_ROTATE - 1` = 2 times with MAX_ROTATE = 3 (trae-adapter.ts:169,
	// cline-adapter.ts:78, gemini-adapter.ts:70), ZCode switches at most
	// quotaSwitchMax = 2 (zcode-product.ts:298), and the two buddy products
	// keep switching until the pool is exhausted (buddy-adapter.ts:1488-1495).
	//
	// 0 disables switching; RotationUntilExhausted means exhaust the pool.
	RotationLimit int
}

// RotationUntilExhausted is the RotationLimit for vendors that keep switching
// accounts until no untried account is left (the reference's buddy adapters
// and the balance selectors, whose loop bound is the candidate count —
// buddy-balance-selector.ts:370).
const RotationUntilExhausted = -1

// ErrDuplicateID rejects a second registration of the same descriptor ID.
var ErrDuplicateID = errors.New("channels: descriptor id is already registered")

// The descriptor registry. Registration happens at boot and request paths only
// read, but registration API is exported, so the table is kept behind a lock
// rather than relying on the caller's discipline.
var (
	registryMu    sync.RWMutex
	registryByID  = map[string]Descriptor{}
	registryOrder []string
)

// Register validates and adds one vendor descriptor. The descriptor is stored
// as a deep copy, so the caller's maps and slices stay its own. It returns an
// error — never a partial registration — when the ID is empty, the wire is
// unknown, or the ID is already registered.
func Register(d Descriptor) error {
	if strings.TrimSpace(d.ID) == "" {
		return errors.New("channels: descriptor id is empty")
	}
	switch d.Wire {
	case WireOpenAIChat, WireAnthropicMessages, WireCustom:
	default:
		return fmt.Errorf("channels: descriptor %q has unknown wire %q", d.ID, d.Wire)
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registryByID[d.ID]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateID, d.ID)
	}
	registryByID[d.ID] = cloneDescriptor(d)
	registryOrder = append(registryOrder, d.ID)
	return nil
}

// Get returns a deep copy of one registered descriptor. The copy is deliberate:
// callers may mutate what they get, and the registry must not see it.
func Get(id string) (Descriptor, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	d, ok := registryByID[id]
	if !ok {
		return Descriptor{}, false
	}
	return cloneDescriptor(d), true
}

// All returns deep copies of every registered descriptor in registration order.
func All() []Descriptor {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Descriptor, 0, len(registryOrder))
	for _, id := range registryOrder {
		out = append(out, cloneDescriptor(registryByID[id]))
	}
	return out
}

// cloneDescriptor deep-copies the mutable parts of a descriptor.
func cloneDescriptor(d Descriptor) Descriptor {
	out := d
	if d.UserAgentByModelPrefix != nil {
		out.UserAgentByModelPrefix = make(map[string]string, len(d.UserAgentByModelPrefix))
		for k, v := range d.UserAgentByModelPrefix {
			out.UserAgentByModelPrefix[k] = v
		}
	}
	if d.ClientHeaders != nil {
		out.ClientHeaders = make(map[string]string, len(d.ClientHeaders))
		for k, v := range d.ClientHeaders {
			out.ClientHeaders[k] = v
		}
	}
	if d.FallbackModels != nil {
		out.FallbackModels = make([]Model, len(d.FallbackModels))
		for i, m := range d.FallbackModels {
			out.FallbackModels[i] = cloneModel(m)
		}
	}
	return out
}

func cloneModel(m Model) Model {
	out := m
	if m.ReasoningEfforts != nil {
		out.ReasoningEfforts = append([]Effort{}, m.ReasoningEfforts...)
	}
	return out
}
