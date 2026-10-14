// Package lanes is the keyless-upstream lane table: everything a lane needs
// known BEFORE any transport exists — its fixed base URL, the OpenAI-shaped
// paths it answers, its auth mode, its probe cadence, the measured per-model
// spec lock and the alias map.
//
// A lane is NOT a mode. Config.EffectiveMode() stays "pooled" (see
// docs/decisions/pool-only-removal.md): the pool and a lane are two
// independent ways to REACH a model, selected by the model id the client
// sent. A lane never acquires a pool token, never admits a session and never
// mutates pool state.
//
// It is a leaf package — stdlib only, archtest row "internal/lanes": {} —
// mirroring modelcat: it owns facts and knows nothing about the wire, the
// pool, or the server. The transport lives in backend/internal/lanewire.
//
// The shipped table is EMPTY and that is a valid, shippable state: every
// lookup misses, the dispatcher falls through to the pool path unchanged and
// /v1/models is byte-identical to its pre-lane response. Iteration 0 of the
// keyless loop (docs/decisions/keyless-lanes.md) lands this skeleton so the
// first lane has somewhere to live.
package lanes

import (
	"net"
	"net/url"
	"strings"
	"time"
)

// AuthMode is how a lane authenticates. AuthNone is the only legal value: a
// lane is keyless, meaning the client's Authorization header is irrelevant
// to the lane's viability. A mode that needed a credential would be a second
// pooled upstream wearing a lane's name, which is what this package exists
// to avoid.
type AuthMode string

// AuthNone is the only auth mode a lane may declare.
const AuthNone AuthMode = "none"

// Shape names one OpenAI-shaped request path a lane answers. Every shape is
// a SEPARATE provider contract: a lane that answers chat may refuse
// /responses, so a lane declares per model which shapes it actually serves
// rather than the gateway assuming they agree.
type Shape string

// The wire shapes a lane model may declare.
const (
	ShapeChat      Shape = "chat"
	ShapeResponses Shape = "responses"
	ShapeMessages  Shape = "messages"
)

// ModelDef is one lane model's spec lock. Every number here is MEASURED, not
// copied from a listing, and each is named for the unit it was measured in —
// ContextTokens is prompt tokens accepted by the probe (not "the context
// window" the provider advertises), MaxOutputTokens is output tokens the
// smallest provider for the same underlying model accepts. Runbook §5: a
// 200 on an oversized prompt proves the gateway tolerated it, not that the
// model read it, so the measurement is what the table records.
type ModelDef struct {
	// ID is the id sent to the lane's own /models and /chat/completions. It
	// may carry the provider's own decoration (Kilo ships
	// `provider/model:free`).
	ID string
	// Alias is the short client-facing id (e.g. `kilo-glm`), canonicalised
	// BEFORE any prefix strip so a short alias never reaches the wire
	// verbatim (runbook anti-pattern #8). Empty means the lane exposes no
	// alias for this model.
	Alias string
	// ContextTokens is the measured prompt-token ceiling.
	ContextTokens int
	// MaxOutputTokens is the measured output-token ceiling.
	MaxOutputTokens int
	// Efforts is the reasoning-effort ladder this model actually accepts,
	// probed one rung at a time: a rung that 400s is an explicit refusal
	// here, never an omitted key, because an omitted key stays selectable
	// in a host picker and fails mid-session.
	Efforts []string
	// Shapes are the wire shapes this model answers.
	Shapes []Shape
	// Tools is true only when a probe produced a real tool_calls emission,
	// not when the model described the call in prose.
	Tools bool
	// Streaming is true when the model answers with a real SSE stream.
	Streaming bool
	// Reasoning is true when a populated reasoning delta was observed.
	Reasoning bool
	// Vision is true only after a solid-colour PNG probe came back described
	// by the model itself; a 200 on an image part does not count.
	Vision bool
}

// Lane is one keyless upstream: a fixed base URL plus the models it serves.
//
// DirectOnly marks a lane that can never ride a relay or a proxy egress. Its
// refusal copy must therefore never advise routing your own egress — the
// advice is wrong for a lane that has no egress choice (runbook §6).
type Lane struct {
	// ID is the lane's short name and its id namespace: `kilo` owns
	// `kilo/<upstream-id>` (see docs/decisions/keyless-lanes.md).
	ID string
	// BaseURL is the lane's fixed origin, no trailing slash and no query.
	BaseURL string
	// ChatPath / ResponsesPath / MessagesPath are the OpenAI-shaped paths
	// the lane answers. Empty means the lane does not serve that shape.
	ChatPath      string
	ResponsesPath string
	MessagesPath  string
	// Auth is always AuthNone; Register rejects anything else.
	Auth AuthMode
	// DirectOnly marks a lane that cannot ride a relay.
	DirectOnly bool
	// ProbeEvery is the cadence at which the lane's health is re-probed.
	ProbeEvery time.Duration
	// Models are the lane's model definitions.
	Models []ModelDef
}

// ShapePath returns the lane's path for shape, and whether the lane serves
// it. An empty path means the lane does not answer that shape at all.
func (l Lane) ShapePath(shape Shape) (string, bool) {
	var p string
	switch shape {
	case ShapeChat:
		p = l.ChatPath
	case ShapeResponses:
		p = l.ResponsesPath
	case ShapeMessages:
		p = l.MessagesPath
	default:
		return "", false
	}
	return p, p != ""
}

// canonicalFor validates every field and returns the normalised lane. A lane
// with a malformed base or path is a typo that would surface as a 404 at
// request time, so it fails here instead.
func (l Lane) canonicalFor() (Lane, error) {
	id := strings.TrimSpace(l.ID)
	if id == "" {
		return l, errField("lane id is empty")
	}
	if id != strings.ToLower(id) || strings.ContainsAny(id, "/:@ \t") {
		return l, errField("lane id " + id + " (lowercase, no '/', ':', '@' or space)")
	}
	u, err := url.Parse(l.BaseURL)
	if err != nil {
		return l, errField("lane " + id + " base URL: " + err.Error())
	}
	if u.Host == "" {
		return l, errField("lane " + id + " base URL host is empty")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return l, errField("lane " + id + " base URL must carry no query or fragment")
	}
	// Plain http is legal only for a literal loopback lane (local runtimes).
	// Any other host must be https: a remote keyless lane carries the
	// client's prompts over that link.
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return l, errField("lane " + id + " base URL scheme " + u.Scheme + " (http is loopback-only)")
	}
	if l.Auth != AuthNone {
		return l, errField("lane " + id + " auth mode " + string(l.Auth) + " (a keyless lane must be " + string(AuthNone) + ")")
	}
	if l.ProbeEvery <= 0 {
		return l, errField("lane " + id + " probe cadence must be positive")
	}
	for _, p := range []struct{ name, value string }{
		{"chat", l.ChatPath}, {"responses", l.ResponsesPath}, {"messages", l.MessagesPath},
	} {
		if p.value == "" {
			// An empty path means the lane does not serve that shape, which is
			// legal; only a DECLARED path must be rooted.
			continue
		}
		if !strings.HasPrefix(p.value, "/") {
			return l, errField("lane " + id + " " + p.name + " path " + p.value + " (must start with '/')")
		}
	}
	return Lane{
		ID:            id,
		BaseURL:       strings.TrimRight(l.BaseURL, "/"),
		ChatPath:      l.ChatPath,
		ResponsesPath: l.ResponsesPath,
		MessagesPath:  l.MessagesPath,
		Auth:          AuthNone,
		DirectOnly:    l.DirectOnly,
		ProbeEvery:    l.ProbeEvery,
		Models:        append([]ModelDef(nil), l.Models...),
	}, nil
}

// isLoopbackHost reports whether host is a literal loopback address. A
// hostname is never loopback: "localhost" is a DNS answer that can be
// steered, so a lane that wants loopback writes the address.
func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// errField keeps every registration rejection on one vocabulary so the caller
// reads the missing reason, never a bare "invalid lane".
type errField string

func (e errField) Error() string { return "lanes: " + string(e) }
