package lanes

import "time"

// ApiAiFree returns the APIsFreeLLM lane: one keyless model served from
// https://api.apiaifree.com/v1.
//
// Verified live 2026-12-26 from this host (anonymous, no Authorization):
// GET /models 200 with the single model `free-ai`; chat non-stream 200; SSE
// streaming 200 ending in [DONE]; native tool_calls in both the JSON and the
// streaming legs. Context recall was earned at 31,648 prompt tokens (31,688
// with the 40-token answer, 99% of the advertised 32,000 budget); larger
// prompts are refused by the upstream's 32,000-token input+answer guard with
// HTTP 413. max_tokens 16000 (the provider's max) was accepted. The lane is
// chat-only (`/responses` and `/messages` were not probed and are not
// declared). Ledger with raw evidence: devdocs/plans/keyless-lanes/apiaifree.md.
//
// The upstream's own docs are silent on tools; the live probe earned the
// flag. Short requests carry roughly 700-850 tokens of upstream prompt
// overhead, `max_tokens` below 256 is floored to 256 by the upstream, and its
// SSE stream has no usage chunk. An Authorization header is accepted and
// ignored; the lane still sends none. The free tier is 1 request/second, 2
// parallel requests, 10,000 requests/day and 10,000,000 tokens/day per IP.
func ApiAiFree() Lane {
	return Lane{
		ID:         "apiaifree",
		BaseURL:    "https://api.apiaifree.com/v1",
		ChatPath:   "/chat/completions",
		Auth:       AuthNone,
		DirectOnly: true,
		ProbeEvery: 15 * time.Minute,
		Models: []ModelDef{
			{
				ID:              "free-ai",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   31648,
				MaxOutputTokens: 16000,
				Tools:           true,
				Streaming:       true,
			},
		},
	}
}
