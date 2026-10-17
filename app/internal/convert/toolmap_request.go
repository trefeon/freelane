// Ported from backend/internal/convert/toolmap_request.go (M0 slice 9).

package convert

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

// Tool-name wire-safety mapping.
//
// The upstream is an OpenAI-shaped tools endpoint: every function name on the
// wire must match ^[A-Za-z0-9_-]{1,64}$ and be unique per request. Client
// harnesses do not all obey the grammar (reference/agents/Codewhale registers
// `web.run`) and some declare the same name twice; ONE illegal or duplicate
// name fails the whole upstream request. The proxy therefore legalizes such
// names for the wire and restores them to the client's own spelling on every
// response path — the client only ever sees its own names.
//
// Design constraint that keeps this safe: the client's tool DEFINITION
// (description + parameter schema) is forwarded untouched (after structural
// normalization). The model fills arguments per the schema it was shown, so
// arguments come back in client shape and only the NAME needs restoring
// downstream. No argument translation, no schema substitution, no invented
// structure.

// ToolMapper is one request's bidirectional tool-name map. Compute it from
// the request body BEFORE normalization (ToUpstream rewrites the request's
// tools array), then thread it to the response relays (FromUpstream restores
// client names). Zero value is valid: nothing maps, relays pass through.
type ToolMapper struct {
	upstreamToClient map[string]string // response path: wire → client original
	clientToUpstream map[string]string // request path: client original → wire
	msgs             int               // len(messages) (or len(input) for Responses) in the scanned body
	tools            int               // len(tools) in the scanned body
}

// Wire tool-name grammar.
const (
	wireToolNameMaxLen = 64
	wireVirtualPrefix  = "mcp__"
	// 8 hex chars of sha256 over the client name: two distinct client names
	// can collapse onto one substituted/truncated base, so the tail carries
	// the uniqueness the base cannot.
	wireHashTailLen = 8
)

// isWireToolNameRune reports whether r may appear in a wire tool name.
func isWireToolNameRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') || r == '_' || r == '-'
}

// wireToolNameOK reports whether name already satisfies the wire grammar
// (length is bytes, matching the upstream's own limit check).
func wireToolNameOK(name string) bool {
	if name == "" || len(name) > wireToolNameMaxLen {
		return false
	}
	for _, r := range name {
		if !isWireToolNameRune(r) {
			return false
		}
	}
	return true
}

// sanitizeWireBase maps every non-grammar rune to '_' and guarantees a
// non-empty, ASCII-only base.
func sanitizeWireBase(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if isWireToolNameRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "tool"
	}
	return b.String()
}

// wireVirtualName returns the wire name for a client tool that cannot put its
// own name on the wire (grammar violation, or a name collision). A legal name
// that fits keeps the mcp__<client name> form; anything else is
// ASCII-legalized, bounded to the wire limit and given a hash-of-the-original
// tail, so distinct client names never collapse onto one wire name.
func wireVirtualName(clientName string) string {
	if wireToolNameOK(clientName) && len(wireVirtualPrefix)+len(clientName) <= wireToolNameMaxLen {
		return wireVirtualPrefix + clientName
	}
	sum := sha256.Sum256([]byte(clientName))
	tail := hex.EncodeToString(sum[:wireHashTailLen/2])
	budget := wireToolNameMaxLen - len(wireVirtualPrefix) - 1 - len(tail)
	base := sanitizeWireBase(clientName)
	if len(base) > budget {
		base = base[:budget]
	}
	return wireVirtualPrefix + base + "_" + tail
}

// resolveUpstreamTool decides the wire name for a client tool: names the wire
// grammar cannot carry are legalized (the ONE reason a request-leg rename
// happens), everything else rides verbatim.
func resolveUpstreamTool(origName string) string {
	if origName == "" {
		return ""
	}
	if !wireToolNameOK(origName) {
		return wireVirtualName(origName)
	}
	return origName
}

// MsgCount is the client message count retained by NewToolMapper (0 when the
// body had no messages/input array). Feeds the console "N MSG" segment.
func (m ToolMapper) MsgCount() int { return m.msgs }

// ToolCount is the client tool count retained by NewToolMapper (0 when the
// body had no tools array). Feeds the console "N TOOL" segment.
func (m ToolMapper) ToolCount() int { return m.tools }

// NewToolMapper scans a raw request body for function-tool names and returns
// the mapper for it. Names that already satisfy the wire grammar produce no
// entry — they round-trip unchanged. body may be nil/invalid (returns empty).
func NewToolMapper(body []byte) ToolMapper {
	var payload struct {
		Messages []json.RawMessage `json:"messages"`
		Input    []json.RawMessage `json:"input"`
		Tools    []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ToolMapper{}
	}
	m := ToolMapper{
		upstreamToClient: make(map[string]string),
		clientToUpstream: make(map[string]string),
	}
	m.msgs = len(payload.Messages)
	if m.msgs == 0 {
		m.msgs = len(payload.Input) // Responses API carries input[], not messages[]
	}
	m.tools = len(payload.Tools)
	for _, t := range payload.Tools {
		name := t.Function.Name
		if name == "" {
			continue
		}
		upstreamName := resolveUpstreamTool(name)
		if upstreamName != "" && upstreamName != name {
			m.clientToUpstream[name] = upstreamName
			// Provisional reverse slot so a mapper used WITHOUT ToUpstream
			// still restores. Ownership is finalized by ToUpstream's ordered
			// pass, which knows which client tool actually claimed the shared
			// wire name: here only the array order is visible, and a client
			// tool whose own name IS the wire name may appear after a
			// legalized one (see TestToolMapperWireNameOwnerRoundTrips).
			if _, taken := m.upstreamToClient[upstreamName]; !taken {
				m.upstreamToClient[upstreamName] = name
			}
		}
	}
	return m
}

// ToUpstream legalizes the request payload's tool entries IN PLACE
// (payload["tools"]) so every wire name fits the upstream grammar and is
// unique. Idempotent. Name-unique: when two client tools resolve to the SAME
// wire name (a duplicate declaration, or a name colliding with another's
// legalized form), the first keeps the wire name and later ones virtualize to
// mcp__<original-hash> — restore already handles the namespace. Strict
// upstreams (DeepSeek, Muse Spark, MiMo) reject duplicate tool names outright
// ("Tool names must be unique"), so dedupe is unconditional.
//
// This pass is also what decides OWNERSHIP of every wire name: the client tool
// that keeps (or claims) a wire name is the one that name restores to, and a
// virtualized tool owns the mcp__<name> it was given. Name uniqueness depends
// on array order, so only this ordered pass can answer that question — a
// reverse map built up front (NewToolMapper) is a provisional guess.
func (m ToolMapper) ToUpstream(payload map[string]any) {
	tools, ok := payload["tools"].([]any)
	if !ok {
		return
	}
	used := make(map[string]bool, len(tools))
	for _, t := range tools {
		tool, ok := t.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := tool["function"].(map[string]any)
		if !ok {
			continue
		}
		name, _ := fn["name"].(string)
		if name == "" {
			continue
		}
		upstreamName, hit := m.clientToUpstream[name]
		if !hit {
			upstreamName = resolveUpstreamTool(name)
		}
		if upstreamName != "" && upstreamName != name {
			fn["name"] = upstreamName
		}
		finalName, _ := fn["name"].(string)
		if finalName == "" {
			continue
		}
		if used[finalName] {
			// Duplicate wire name: virtualize this later occurrence so the
			// wire stays name-unique. Both entries stay callable; restore
			// maps the virtual name back to the client name downstream.
			// wireVirtualName also guarantees the result is a legal wire
			// name; the counter keeps it unique even when the client offered
			// the very same illegal name twice (whose virtualization is
			// idempotent, so the plain form would collide with itself).
			virt := wireVirtualName(name)
			for i := 2; used[virt]; i++ {
				virt = wireVirtualName(name + "#" + strconv.Itoa(i))
			}
			if m.upstreamToClient != nil {
				m.upstreamToClient[virt] = name
			}
			if m.clientToUpstream != nil {
				m.clientToUpstream[name] = virt
			}
			fn["name"] = virt
			finalName = virt
		} else if name == finalName {
			// The client's own name IS the wire name (nothing was renamed),
			// so THIS tool owns the slot: NewToolMapper pre-registers reverse
			// slots in array order but cannot know which client tool claims a
			// shared wire name, so a legalized tool's entry here would hand
			// this tool's calls to the wrong client tool (Roo-Code offers
			// both write_file and write_to_file whose legalized name
			// collides).
			delete(m.upstreamToClient, finalName)
		} else {
			// First claimer of a legalized wire name owns the reverse slot.
			if m.upstreamToClient != nil {
				m.upstreamToClient[finalName] = name
			}
		}
		used[finalName] = true
	}
}

// RenameRequestToolChoice points tool_choice at the legalized wire name when
// the client pinned a name that could not ride verbatim. Handles both string
// form ("auto") and structured form {"type":"function","function":{"name":...}}.
func (m ToolMapper) RenameRequestToolChoice(payload map[string]any) {
	tc, ok := payload["tool_choice"]
	if !ok || tc == nil {
		return
	}
	rename := func(name string) string {
		if upstreamName, hit := m.clientToUpstream[name]; hit && upstreamName != "" {
			return upstreamName
		}
		return resolveUpstreamTool(name)
	}
	switch v := tc.(type) {
	case string:
		if v != "none" && v != "auto" && v != "required" {
			payload["tool_choice"] = rename(v)
		}
	case map[string]any:
		if fn, ok := v["function"].(map[string]any); ok {
			if name, _ := fn["name"].(string); name != "" {
				fn["name"] = rename(name)
			}
		}
	}
}

// RenameMessagesToolCalls legalizes tool_calls function names in prior
// assistant messages so the upstream wire carries the same spelling as the
// tools definition array.
func (m ToolMapper) RenameMessagesToolCalls(payload map[string]any) {
	msgs, ok := payload["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return
	}
	rename := func(name string) string {
		if upstreamName, hit := m.clientToUpstream[name]; hit && upstreamName != "" {
			return upstreamName
		}
		return resolveUpstreamTool(name)
	}
	for _, msgItem := range msgs {
		msg, ok := msgItem.(map[string]any)
		if !ok {
			continue
		}
		tcs, ok := msg["tool_calls"].([]any)
		if !ok {
			continue
		}
		for _, tcItem := range tcs {
			tc, ok := tcItem.(map[string]any)
			if !ok {
				continue
			}
			fn, ok := tc["function"].(map[string]any)
			if !ok {
				continue
			}
			if name, ok := fn["name"].(string); ok && name != "" {
				fn["name"] = rename(name)
			}
		}
	}
}

// FromUpstreamChunk restores client tool names in one upstream SSE chunk or
// completion object, IN PLACE: walks choices[].delta.tool_calls[] and
// choices[].message.tool_calls[], rewriting function.name. Returns the chunk
// unchanged (same semantics as callers' other in-place mutators). raw is the
// already-marshaled JSON; callers re-marshal only when this returns true.
func (m ToolMapper) FromUpstreamChunk(chunk map[string]any) bool {
	if len(m.upstreamToClient) == 0 {
		return false
	}
	changed := false
	restore := func(fn map[string]any) {
		if fn == nil {
			return
		}
		name, _ := fn["name"].(string)
		if name == "" {
			return
		}
		// Single restore path: RestoreName is map-first and strips the mcp__
		// prefix only when the request leg added it, so both chunk shapes
		// share one collision-free semantic.
		if orig := m.RestoreName(name); orig != name {
			fn["name"] = orig
			changed = true
		}
	}
	choices, ok := chunk["choices"].([]any)
	if !ok {
		return false
	}
	for _, raw := range choices {
		choice, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if delta, ok := choice["delta"].(map[string]any); ok {
			if tcs, ok := delta["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					tcMap, _ := tc.(map[string]any)
					if tcMap == nil {
						continue
					}
					fn, _ := tcMap["function"].(map[string]any)
					restore(fn)
				}
			}
		}
		if msg, ok := choice["message"].(map[string]any); ok {
			if tcs, ok := msg["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					tcMap, _ := tc.(map[string]any)
					if tcMap == nil {
						continue
					}
					fn, _ := tcMap["function"].(map[string]any)
					restore(fn)
				}
			}
		}
	}
	return changed
}

// RestoreName maps one upstream tool name back to the client's original
// (identity when unmapped). Used by the Anthropic stream state machine,
// which tracks names outside the chunk-JSON shapes above.
//
// Every response leg keys pre-restore on the LEGALIZED wire name: the exact
// bytes the request leg put on the wire (grammar-legalized form). Map-first:
// consult upstreamToClient, then the legalized form of an illegal echo (a
// model emitting the client's own illegal spelling instead of the legalized
// wire resolves through the same wireVirtualName to the same client), then
// strip the mcp__ prefix ONLY when the request leg added it (the stripped
// name maps back to this exact upstream name in clientToUpstream, i.e. a
// virtualized name). A client-native mcp__* name passed through verbatim on
// the request leg — no map entry — so it passes through verbatim here
// instead of being corrupted by a blind prefix strip.
func (m ToolMapper) RestoreName(name string) string {
	if orig, ok := m.upstreamToClient[name]; ok {
		return orig
	}
	if name != "" && !wireToolNameOK(name) {
		if legal := wireVirtualName(name); legal != name {
			if orig, ok := m.upstreamToClient[legal]; ok {
				return orig
			}
		}
	}
	if strings.HasPrefix(name, "mcp__") {
		if stripped := strings.TrimPrefix(name, "mcp__"); stripped != "" {
			if up, ok := m.clientToUpstream[stripped]; ok && up == name {
				return stripped
			}
		}
	}
	return name
}

// Len reports how many names the mapper restores. Zero = identity mapper;
// relays use it to skip their restore pass entirely.
func (m ToolMapper) Len() int { return len(m.upstreamToClient) }
