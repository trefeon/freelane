# Vendor tool-call behavior per model family (+ CLI defenses + gateway verdicts)

> Vendor docs fetched 2026-10-07 + CLI 0.2.19 bundle + clone @107d74b5a.
> Sibling note: `TOOL-CAPTURES.md` (live wire proof from VPS lab).

| Family | Schema dialect | Parallel | Dup names | tool_choice | Quirks |
|---|---|---|---|---|---|
| DeepSeek | OpenAI tools[]; strict=beta base + all-strict + server-validated subset | Yes (thinking-mode loop; ~128 cap, secondary) | 64-char limit; dup-reject unfound [WHITE SPOT] | auto + others (reasoner 400s reported on some values) | reasoning_content echo MANDATORY with tools (400 otherwise); thinking toggle + effort map; no mid-conversation insertion on Chat Completions |
| GPT (luna served, 6.1-sol tier) | JSON Schema + strict Structured Outputs; 6.x REQUIRE Responses API | Yes (`parallel_tool_calls` default true) | dup 400 reported [INFERENCE] | auto/none/required + named | Client-driven loop, no server turn cap; invalid strict 400s pre-conversion |
| GLM (default model) | OpenAI-compat tools[]; NO strict flag; choice = auto ONLY | Yes (interleaved thinking between calls) | Undocumented [WHITE SPOT] | auto ONLY | Interleaved thinking default; preserved-thinking order-fidelity; 5.3 forced thinking |
| MiMo | OpenAI-compat; name regex `[A-Za-z0-9_-]{1,64}`; strict bool default false | Yes (tool_calls 1+, streaming index) | Undocumented [WHITE SPOT] | auto ONLY — non-auto STRIPPED server-side | reasoning_content keep recommended (not 400); thinking default-on; "model may hallucinate params — VALIDATE" |
| Solar | OpenAI Chat shape; `additionalProperties:false` in examples; no strict flag | Yes (`parallel_tool_calls` both poles demoed) | Undocumented [WHITE SPOT] | auto + named | "JSON may not always be valid"; no reasoning channel |
| Gemini (tier) | NATIVE `functionDeclarations` (OpenAPI-3 subset), NOT tools[]; new Interactions API takes OpenAI-style | Yes + COMPOSITIONAL (chained) | Weak signal only [WHITE SPOT] | AUTO/ANY/NONE modes | Unique id per call, echo in result; generateContent vs Interactions APIs coexist |
| Claude (tier) | NATIVE `{name,description,input_schema}`; strict = grammar-constrained sampling | Yes default-on, order NOT prescribed; one tool_result per call in NEXT SINGLE user msg | Result-id uniqueness enforced; name-dup unfetched [WHITE SPOT] | — | Non-strict may mistype; loop fully client-side |
| Stealth (Bunny) | NO public docs [WHITE SPOT] — treat OpenAI-compat | Unknown — verify on First Contact | Unknown | Unknown | Unknown |

## CLI defenses (bundle 0.2.19)

- `maxAgentSteps` local cap (no vendor caps iterations); AI-SDK stream tool-error
  passthrough-to-retry; server-side MALFORMED_TOOL_CALL_JSON + UNKNOWN_TOOL_CALL
  counters; ordering repair (drops split call+result); XML envelope
  `codebuff_tool_call` for non-native path. NOT defended: dup-name handling,
  reasoning echo-back helper (gateway-side instead). CLI never sends
  `parallel_tool_calls` (own sequential loop).

## Gateway verdicts

- MIRRORED: dup names (first-wins→`mcp__*`), illegal names, strict client
  contract, reasoning echo, stream stitch, parallel/tool_choice passthrough.
- GAP (minor): GLM-auto-only / MiMo-non-auto tool_choice passed verbatim →
  silently downgraded (normalize-to-auto or explicit 400 would be better).
- GAP (client-scope): no arg-JSON-vs-schema validation (MiMo+Solar warnings).
- By design: no turn-loop cap (single-shot translation).
- WHITE SPOTS: Gemini/Claude native shapes on tier legs (translated or
  OpenAI-compat? no in-repo oracle), Solar/stealth strict, per-family dup rules.
