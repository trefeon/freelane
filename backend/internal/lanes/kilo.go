package lanes

import "time"

// Kilo returns the Kilo Gateway lane: keyless free models served from
// https://ai-gateway.kilo.ai/api/v1.
//
// Verified live 2026-10-15; catalog, host and specs refreshed live
// 2026-12-26 from this host (anonymous, no Authorization): the new canonical
// ai-gateway.kilo.ai host serves the identical catalog as api.kilo.ai's
// legacy gateway path, with 15 isFree:true rows. Four ids registered on
// 2026-10-15 are gone from the free catalog and answer 404 model_not_found on
// the wire (nvidia/nemotron-3-super-120b-a12b:free,
// dots-studio/dots-3-note-preview:free, cohere/north-mini-code:free,
// liquid/lfm-2.5-2.6b:free), so they were removed instead of left as dead
// /v1/models rows. The three kept Nvidia models and the new
// upstage/solar-mini-4-5-free answered 200 without Authorization; solar-mini
// was spec-locked on 2026-12-26 (SSE, native tool_calls, max_tokens 131072
// accepted, 131,072-token planted-marker recall) and is chat-only until
// /responses is probed for it. nvidia/nemotron-3.5-lightning:free's
// max_completion claim dropped to 65,000, so its output lock follows the
// provider ceiling.
//
// The spec lock is measured, never copied from a listing — ContextTokens is
// the largest probe size the model still recalled a planted marker from, and
// MaxOutputTokens is the smallest of (the acceptance boundary, the
// provider's own max_completion claim) so a client never requests an output
// the provider would refuse. Ledger with dates and raw results:
// devdocs/plans/keyless-lanes/kilo.md.
//
// The free/paid discriminator on Kilo is the PAID_MODEL_AUTH_REQUIRED code on
// an anonymous request, never the pricing fields; this table only carries ids
// whose free status was re-verified live.
//
// Not in this table (the ledger has the evidence): router ids (kilo-auto/free,
// openrouter/free, ~recursive/flint-latest:free) route to changing models;
// nvidia/nemotron-3.5-content-safety:free has no tool endpoints (404);
// stealth/glyph-cluster never emitted a native tool_call in two attempts;
// prime-intellect/intellect-4:free, liquid/lfm-3-1.7b:free and
// particle-ai/particle-1:free answered 429 temporarily rate-limited upstream
// on 2026-12-26; scaledown/toolcall:free refuses requests without tools (400,
// tool-only); recursive/flint-v1.1:free and reflection/beam-contributor
// answered liveness 200 on 2026-12-26 but were not spec-locked yet — each
// re-enters via a follow-up probe.
func Kilo() Lane {
	return Lane{
		ID:            "kilo",
		BaseURL:       "https://ai-gateway.kilo.ai/api/v1",
		ChatPath:      "/chat/completions",
		ResponsesPath: "/responses",
		Auth:          AuthNone,
		DirectOnly:    true,
		ProbeEvery:    15 * time.Minute,
		Models: []ModelDef{
			{
				ID:              "nvidia/nemotron-3.5-super-vl:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   524288,
				MaxOutputTokens: 131072,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
				Vision:          true,
			},
			{
				ID:              "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   131072,
				MaxOutputTokens: 65536,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
				Vision:          true,
			},
			{
				ID:              "nvidia/nemotron-3.5-lightning:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   524288,
				MaxOutputTokens: 65000,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
			{
				ID:              "upstage/solar-mini-4-5-free",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   131072,
				MaxOutputTokens: 131072,
				Tools:           true,
				Streaming:       true,
			},
		},
	}
}
