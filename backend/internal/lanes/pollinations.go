package lanes

import "time"

// Pollinations returns the Pollinations Classic lane: one keyless model
// served from https://text.pollinations.ai/v1.
//
// Verified live 2026-12-26 from this host (anonymous, no Authorization):
// GET /models 200 at the domain root with the single model `openai-fast`;
// POST /v1/chat/completions non-stream 200; POST stream:true 200 with a real
// SSE stream ending in [DONE]; native tool_calls emitted with
// tool_choice:"auto". The prompt budget is enforced in CHARACTERS, not
// tokens: the upstream refuses prompts over 16,000 characters (messages plus
// tool definitions) with 413 PAYLOAD_TOO_LARGE. A 14,402-character prompt
// recalled all three planted markers at usage.prompt_tokens 2,402; the next
// rung (17,902 characters) was refused, so ContextTokens records the measured
// 2,402-token recall rather than the "about 4,000 tokens" prose. The reply
// cap is 1,500 tokens: max_tokens 1501 on a long-output prompt returned
// exactly 1,500 completion tokens with finish_reason "length".
//
// The Classic API paces anonymous callers at one reply every 45 seconds per
// network and 100 replies/day; beyond that it answers 402 FREE_LIMIT with a
// Retry-After (observed 39s) — see classify.go's 402+Retry-After rule. Results
// are cached per request URL, so identical prompts replay the cached reply.
// Ledger with raw evidence: devdocs/plans/keyless-lanes/pollinations.md.
func Pollinations() Lane {
	return Lane{
		ID:         "pollinations",
		BaseURL:    "https://text.pollinations.ai/v1",
		ChatPath:   "/chat/completions",
		Auth:       AuthNone,
		DirectOnly: true,
		ProbeEvery: 60 * time.Minute,
		Models: []ModelDef{
			{
				ID:              "openai-fast",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   2402,
				MaxOutputTokens: 1500,
				Tools:           true,
				Streaming:       true,
			},
		},
	}
}
