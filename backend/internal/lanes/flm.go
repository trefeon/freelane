package lanes

import "time"

// Flm returns the FLM (stonechat) lane: one keyless auto-routed model served
// from https://flm.stonech.at/v1.
//
// Verified live 2026-12-26 from this host (anonymous, no Authorization):
// GET /models 200 with the single model `auto`; chat non-stream 200; SSE
// streaming 200 ending in [DONE]; native tool_calls in both the JSON and the
// streaming legs. Context recall was earned at 64,500 prompt tokens and the
// next rung (66,500) was refused with 400 "Input exceeds the maximum of
// 65536 tokens", so ContextTokens is 65536. max_tokens 8192 (the provider's
// advertised ceiling) was accepted; larger values are accepted upstream but
// the documented cap is 8192, so the lock stays at the claim. The lane is
// chat-only (`/responses` and `/messages` were not probed and are not
// declared); FLM answers with text only. Ledger with raw evidence:
// devdocs/plans/keyless-lanes/flm.md.
//
// The free tier is paced at 60 requests/minute, 20,000 requests/day and
// 10,000,000 tokens/day per IP; the single `auto` id is selected by the
// upstream (any client model string is ignored on the wire, and the lane
// transport rewrites it to `auto`). The lane is a community relay: never use
// it for sensitive prompts.
func Flm() Lane {
	return Lane{
		ID:         "flm",
		BaseURL:    "https://flm.stonech.at/v1",
		ChatPath:   "/chat/completions",
		Auth:       AuthNone,
		DirectOnly: true,
		ProbeEvery: 15 * time.Minute,
		Models: []ModelDef{
			{
				ID:              "auto",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   65536,
				MaxOutputTokens: 8192,
				Tools:           true,
				Streaming:       true,
			},
		},
	}
}
