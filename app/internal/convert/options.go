// Ported from backend/internal/convert/options.go (M0 slice 6; the request,
// compression and reasoning knobs landed with slice 8).

package convert

// Options carries the per-call knob set for the convert entry points. A
// caller resolves them once (e.g. from the config slice) instead of on the
// per-chunk hot path.
type Options struct {
	// CompressPrompt enables optional prompt & context compression (#58):
	// middle user/assistant content turns beyond the trailing budget are
	// dropped and summarized by one marker message. Default off.
	CompressPrompt bool
	// CacheControlInjection enables DeepSeek prompt-cache cache_control
	// injection (#84). Default enabled.
	CacheControlInjection bool
	// ReasoningInContent is the think-tag label when reasoning_content is
	// folded into delta.content (#44), or "" when disabled. An empty value
	// keeps the reasoning channel separate.
	ReasoningInContent string
	// MaxSchemaNodes is the per-request tool-schema normalization node
	// budget: beyond it remaining structure is returned unchanged.
	MaxSchemaNodes int
	// ReasoningLookup restores cached reasoning content for assistant
	// messages in multi-turn requests (issue #251): threaded per-call so two
	// Servers in one process never share one hook (the legacy process-global
	// SetReasoningLookup was silently overwritten by the second New).
	ReasoningLookup ReasoningLookupFn

	// CompressKeepLast is the number of trailing messages always kept
	// during compression.
	CompressKeepLast int
	// CompressMaxContentBytes caps string content on kept user/assistant
	// turns (never the last message, never tool results).
	CompressMaxContentBytes int
}

// Default option values. Exported so callers that resolve the feature modes
// from configuration can build Options without re-deriving the legacy
// numbers.
const (
	DefaultMaxSchemaNodes          = 100_000
	DefaultCompressKeepLast        = 10
	DefaultCompressMaxContentBytes = 8 << 10
)

// DefaultOptions returns the option set matching the legacy package-wide
// defaults for the convert knobs.
//
// M0 slice 8: the app never reads env — the config slice supplies values and
// constructs Options — so these are the legacy no-env defaults: compression
// off, cache_control injection on, no reasoning fold, plus the default
// budgets. The legacy env shim's reasoningInContentTag ("think", the label a
// bare boolean REASONING_IN_CONTENT resolved to) is not ported: its only
// consumer was that shim.
func DefaultOptions() Options {
	return Options{
		CompressPrompt:          false,
		CacheControlInjection:   true,
		ReasoningInContent:      "",
		MaxSchemaNodes:          DefaultMaxSchemaNodes,
		CompressKeepLast:        DefaultCompressKeepLast,
		CompressMaxContentBytes: DefaultCompressMaxContentBytes,
	}
}
