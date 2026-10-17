// Ported from backend/internal/convert/options.go (M0 slice 6).

package convert

// Options carries the per-call knob set for the convert entry points.
//
// M0 slice 6 ports the subset the SSE sanitizer consumes: only
// ReasoningInContent. The legacy Options also carried CompressPrompt /
// CacheControlInjection / MaxSchemaNodes / ReasoningLookup /
// CompressKeepLast / CompressMaxContentBytes plus the Default* constants —
// those belong to the request/compression/accumulator knobs and land with
// their own slices.
type Options struct {
	// ReasoningInContent is the think-tag label when reasoning_content is
	// folded into delta.content (#44), or "" when disabled. An empty value
	// keeps the reasoning channel separate.
	ReasoningInContent string
}

// DefaultOptions returns the option set matching today's package-wide
// defaults for the convert knobs.
//
// M0 slice 6: the legacy env reads (COMPRESS_PROMPT /
// CACHE_CONTROL_INJECTION / REASONING_IN_CONTENT) are omitted — the config
// slice constructs Options from config, and until then the defaults are the
// zero value (no compression, no fold).
func DefaultOptions() Options {
	return Options{}
}
