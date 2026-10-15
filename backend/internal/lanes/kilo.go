package lanes

import "time"

// Kilo returns the Kilo Gateway lane: keyless free models served from
// https://api.kilo.ai/api/gateway.
//
// Verified live 2026-10-15 from this host (anonymous, no Authorization):
// GET /models 200 with 16 isFree:true rows; chat + /responses 200 streaming;
// real tool_calls emitted by every model in this table. The spec lock is
// measured, never copied from the listing — ContextTokens is the largest
// probe size the model still recalled a planted marker from, and
// MaxOutputTokens is the smallest of (the acceptance boundary, the
// provider's own max_completion claim) so a client never requests an output
// the provider would refuse. Ledger with dates and raw results:
// devdocs/plans/keyless-lanes/kilo.md.
//
// The free/paid discriminator on Kilo is the PAID_MODEL_AUTH_REQUIRED code on
// an anonymous request, never the pricing fields; this table only carries ids
// whose free status was re-verified live.
//
// Not in this table (the ledger has the evidence): the two router ids
// (kilo-auto/free, openrouter/free) route to changing models;
// nvidia/nemotron-3.5-content-safety:free has no tool endpoints (404);
// stealth/glyph-cluster never emitted a native tool_call in two attempts;
// nvidia/nemotron-3-ultra-550b-a55b:free, poolside/laguna-s-2.1:free,
// poolside/laguna-xs-2.1:free and stepfun/step-5-preview-free answered but
// could not be spec-locked on 2026-10-15 (provider overload / provider rate
// limits) — each re-enters via a follow-up probe, as does
// thinkingmachines/inkling-small:free, which was daily-limit blocked.
func Kilo() Lane {
	return Lane{
		ID:            "kilo",
		BaseURL:       "https://api.kilo.ai/api/gateway",
		ChatPath:      "/chat/completions",
		ResponsesPath: "/responses",
		Auth:          AuthNone,
		DirectOnly:    true,
		ProbeEvery:    15 * time.Minute,
		Models: []ModelDef{
			{
				ID:              "nvidia/nemotron-3-super-120b-a12b:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   131072,
				MaxOutputTokens: 131072,
				Efforts:         []string{"minimal", "low", "medium", "high", "xhigh"},
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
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
				ID:              "dots-studio/dots-3-note-preview:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   262144,
				MaxOutputTokens: 262144,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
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
				ID:              "cohere/north-mini-code:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   32768,
				MaxOutputTokens: 64000,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
			{
				ID:              "nvidia/nemotron-3.5-lightning:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   524288,
				MaxOutputTokens: 65536,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
			{
				ID:              "liquid/lfm-2.5-2.6b:free",
				Shapes:          []Shape{ShapeChat, ShapeResponses},
				ContextTokens:   32768,
				MaxOutputTokens: 8192,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
		},
	}
}
