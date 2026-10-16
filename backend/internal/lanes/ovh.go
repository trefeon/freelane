package lanes

import "time"

// Ovh returns the OVHcloud AI Endpoints lane: keyless free models served from
// https://oai.endpoints.kepler.ai.cloud.ovh.net/v1.
//
// Verified live 2026-10-16 from this host (anonymous, no Authorization):
// GET /models 200 with 23 rows (11 chat-capable); chat streaming 200 with a
// real tool_calls emission by every model in this table. This is the first
// **chat-only** lane: the upstream answers /responses with 422 for every id
// (its deserializer refuses the array `input` shape), so ResponsesPath is
// empty and every model declares ShapeChat alone.
//
// The spec lock is measured, never copied from a listing — ContextTokens is
// the largest rung from which the model still recalled a planted marker (the
// next rung returned 400), MaxOutputTokens the largest rung the upstream
// accepted. For five ids a mid-bisect 429 (throttling, never a refusal)
// stopped the bisect above the floor, so the last accepted rung ships
// conservatively and a clean-window re-probe is owed (ledger Open table).
// Community catalogs (models.dev + OpenRouter) were recorded as
// corroboration; where they disagree with the probe — OVH caps gpt-oss at
// 65536 prompt tokens, below the model's own 131072 — the measured number is
// what this table serves. Ledger with dates and raw results:
// devdocs/plans/keyless-lanes/ovh.md.
//
// Not in this table (the ledger has the evidence):
// Qwen2.5-VL-72B-Instruct sees images (red/blue PNG probe passed) but the
// upstream answers 400 "feature 'tool calls' is not currently supported" in
// both auto and tool_choice:required modes — worthless in an agentic turn,
// and models.dev independently lists tools:false for the same row.
// Qwen3.5-9B, Mistral-Nemo-Instruct-2407 and Mistral-7B-Instruct-v0.3 were
// not probed (weaker set; promote only if wanted).
func Ovh() Lane {
	return Lane{
		ID:         "ovh",
		BaseURL:    "https://oai.endpoints.kepler.ai.cloud.ovh.net/v1",
		ChatPath:   "/chat/completions",
		Auth:       AuthNone,
		DirectOnly: true,
		// A 2 RPM anonymous budget wants a kinder cadence than the Kilo
		// lane's 15m; no background prober is wired yet either way.
		ProbeEvery: 30 * time.Minute,
		Models: []ModelDef{
			{
				ID:              "gpt-oss-120b",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   65536,
				MaxOutputTokens: 2048,
				Efforts:         []string{"low", "medium", "high"},
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
			{
				ID:              "gpt-oss-20b",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   65536,
				MaxOutputTokens: 2048,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
			},
			{
				ID:              "Qwen3.5-397B-A17B",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   131072,
				MaxOutputTokens: 131072,
				Efforts:         []string{"minimal", "low", "medium", "high", "xhigh"},
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
				Vision:          true,
			},
			{
				ID:              "Qwen3.6-27B",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   131072,
				MaxOutputTokens: 2048,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
				Vision:          true,
			},
			{
				ID:              "Qwen3.8-27B",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   131072,
				MaxOutputTokens: 4096,
				Tools:           true,
				Streaming:       true,
				Reasoning:       true,
				Vision:          true,
			},
			{
				ID:              "Meta-Llama-3_3-70B-Instruct",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   65536,
				MaxOutputTokens: 2048,
				Tools:           true,
				Streaming:       true,
			},
			{
				ID:              "Mistral-Small-3.2-24B-Instruct-2506",
				Shapes:          []Shape{ShapeChat},
				ContextTokens:   65536,
				MaxOutputTokens: 65536,
				Tools:           true,
				Streaming:       true,
				Vision:          true,
			},
		},
	}
}
