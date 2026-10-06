# FreeBuff strict tool-calling map (30 current + 9 upstream + 12 gaps)

Key finding: vendor strict = history-shape 400s (DeepSeek orphan, Claude prefill), NOT OpenAI strict:true;
proxy round-trips strict markers unverified with coerce-to-{} fallbacks and opaque-502 tool 400s.

## A. Current layer — OpenAI chat/completions (8 rows)

| tool | kind | params | required-strict | source | notes | Gap |
|---|---|---|---|---|---|---|
| tools[] passthrough+normalize | openai-in | tools[] array | strict: unverified round-trip | backend/openai/convert_request.go:12-35,141; backend/openai/schemacache_store.go:43-71,231-293 | normalize only, no strict enforcement | GAP-1 loose |
| strict marker opaque | openai-in | strict?: boolean | strict: opaque | backend/openai/schemacache_store.go:38-71; backend/openai/conformance_roo_test.go:30-51; backend/openai/conformance_continue_test.go:52-120 | marker stored, never acted on | GAP-2 |
| required/additionalProperties verbatim | openai-in | function.parameters passthrough | strict: verbatim | backend/openai/conformance_roo_test.go:43-50; backend/openai/convert_schema_test.go:9-173 | echoed without validation | GAP-3 |
| functions/function_call rewrite | openai-compat | functions[] + function_call{} | strict: none | backend/openai/convert_request.go:88-118; backend/openai/harness_compatibility_test.go:259-261 | legacy rewrite path | GAP-4 |
| tool_choice validated | openai-in | tool_choice enum/string | strict: validated enum | backend/openai/openai.go:139-156; backend/openai/request_params_test.go:42-77 | enum-checked | GAP-1 |
| allowed_tools / non-function 400 | openai-gate | allowed_tools[] | strict: 400 gate | backend/openai/openai.go:105-108,127-152 | non-function tool → 400 | no-gap |
| end_turn injection hollow | openai-inject | end_turn tool | strict: none | backend/openai/schemacache_endturn.go:3-19; backend/openai/convert_schema_test.go:370-412,436-499 | injected but hollow | GAP-5 |
| rename-without-reshape | openai-map | tool name map | strict: none | backend/openai/toolmap_request.go:21-25,215-266; backend/openai/engine.go:66-71 | names remapped, shapes untouched | GAP-6 |

## B. Current layer — Anthropic (5 rows)

| tool | kind | params | required-strict | source | notes | Gap |
|---|---|---|---|---|---|---|
| tools wrap | anthropic-in | tools[] wrapped | strict: none | backend/anthropic/anthropic.go:218-242,144-150 | wrap only | GAP-7 |
| tool_choice wrap | anthropic-in | tool_choice | strict: none | backend/anthropic/anthropic.go:613-648,243-250 | — | GAP-8 |
| tool_use → tool_calls | anthropic-out | tool_use blocks | strict: none | backend/anthropic/anthropic.go:360-426,650-694 | block translation | GAP-9 |
| tool_result → role:tool | anthropic-out | tool_result blocks | strict: none | backend/anthropic/anthropic.go:316-358,428-508 | role remap | GAP-10 |
| output_format → response_format | anthropic-in | output_format{} | strict: none | backend/anthropic/anthropic.go:187-210 | field rename | GAP-11 |

## C. Current layer — Responses + relays (5 rows)

| tool | kind | params | required-strict | source | notes | Gap |
|---|---|---|---|---|---|---|
| flat tools wrap (strict:false verbatim) | responses-in | tools[] flat | strict: false verbatim | backend/openai/responses.go:210-244; backend/openai/conformance_opencode_responses_test.go:42-69; backend/openai/conformance_pi_omp_test.go:279-289 | strict echoed false, never true | GAP-12 |
| function_call replay | responses-out | function_call items | strict: none | backend/openai/responses.go:280-428 | replay path | GAP-13 |
| OpenAI stream relay | stream-relay | delta.tool_calls | strict: none | backend/openai/openai_stream.go:23-83; backend/openai/openai_stream_rewrite.go:14-53; backend/openai/toolmap_response.go:3-66 | streaming rewrite | GAP-14 |
| Responses stream relay | stream-relay | response.output items | strict: none | backend/openai/responses_stream.go:46-76,176-222,400-402,488-494; backend/openai/responses.go:430-494 | — | GAP-14 |
| Anthropic relays parseJSONArgs-{} fallback | stream-relay | JSON args | strict: coerce-to-{} fallback | backend/anthropic/anthropic_json.go:49-52,180-216,234-253; backend/anthropic/anthropic_stream.go:309-348,409-422; backend/anthropic/anthropic.go:696-710 | bad-JSON → {} instead of 400 | GAP-15 |

## D. Current layer — upstream send + classify (3 rows)

| tool | kind | params | required-strict | source | notes | Gap |
|---|---|---|---|---|---|---|
| ChatCompletions + injectEnvelope (tools-untouched) | upstream-send | envelope passthrough | strict: none | backend/upstream/chat.go:61-185,307-415 | tools pass through untouched | no-gap |
| classifyError (no tool arm, default 502) | classify | error body | strict: none | backend/upstream/classify.go:24-212,176-177,201-211 | tool 400s surface as opaque 502 | GAP-16 |
| session.go (no tool surface) | session | — | — | backend/upstream/session.go | no tool surface | no-gap |

## E. Upstream vendor strict (9 rows)

| tool | kind | params | required-strict | source | notes | Gap |
|---|---|---|---|---|---|---|
| orphan 400 + heal | vendor-strict | unfinished tool_calls | 400 history-shape | upstream/run-agent-step.ts:311-318; upstream/run-agent-step-unfinished-tool-calls.test.ts:60-66 | DeepSeek orphan shape, not strict:true | — |
| prefill guard | vendor-strict | prefill block | history-shape guard | upstream/run-agent-step.ts:338-343 | Claude prefill shape | GAP-17 |
| z.toJSONSchema io:input verbatim LOOSE | vendor-schema | zod → JSON schema | LOOSE verbatim | upstream/foreign-client-signals.ts:268-272; upstream/foreign-client-wire-tools.ts:9-33; upstream/compile-tool-definitions.ts:37-40 | KEY FINDING: vendor-strict-is-history-shape-not-strict:true | — |
| ensureJsonSchemaCompatible passthrough fallback | vendor-schema | schema compat | passthrough fallback | upstream/tools/prompts.ts:41-57; upstream/templates/prompts.ts:13-20; upstream/prompts-schema-handling.test.ts:28-278 | — | GAP-18 |
| ensureZodSchema | vendor-schema | schema coerce | coerce | upstream/tools/prompts.ts:27-39; upstream/test:260-277 | — | GAP-19 |
| toTokenCountInputSchema type:object backfill | vendor-schema | schema backfill | backfill | upstream/run-agent-step.ts:109-149 | — | GAP-20 |
| safeParse-throw pattern | vendor-strict | zod safeParse | throw on mismatch | upstream/run-programmatic-step.ts:289-293; upstream/run-programmatic-step.test.ts:976-978 | — | — |
| test-only closed fixtures | vendor-test | closed fixtures | closed (test-only) | upstream/tool-validation-error.test.ts:702-706; upstream/prompts-schema-handling.test.ts:211-213 | non-contract, tests only | — |
| foreign subset gate LOOSE | vendor-gate | subset gate | LOOSE | upstream/foreign-client-signals.ts:293-344,304-323; upstream/request_tools_630_test.go:5-32 | — | GAP-21 |

## F. Gaps (12 rows)

| tool | kind | params | required-strict | source | notes | Gap |
|---|---|---|---|---|---|---|
| strict round-trip unverified | gap | strict marker | — | §A rows 1-2 | strict echoed but never enforced end-to-end | GAP-1 |
| strict marker opaque | gap | strict?: boolean | — | §A row 2 | stored, no downstream effect | GAP-2 |
| schema verbatim, unvalidated | gap | parameters{} | — | §A row 3 | no required/additionalProperties check | GAP-3 |
| end_turn hollow | gap | end_turn | — | §A row 7 | injected tool has no handler depth | GAP-5 |
| reshape missing on rename | gap | tool names | — | §A row 8 | rename without shape adaptation | GAP-6 |
| anthropic tool_choice lossy | gap | tool_choice | — | §B rows 1-2 | choice semantics weakened in wrap | GAP-7/8 |
| tool_use/result round-trip lossy | gap | tool_use/tool_result + relays | — | §B rows 3-4 + §C row 5 | block translation + {} fallback hide errors | GAP-9/10/15 |
| stream relay drops strict | gap | stream deltas | — | §C rows 2-4 | replay/relay paths ignore strict | GAP-13/14 |
| tool 400s → opaque 502 | gap | upstream errors | — | §D row 2 | classifyError has no tool arm | GAP-16 |
| prefill/orphan history-shape only | gap | history shapes | — | §E rows 1-2 | vendor 400s are shape guards, not strict:true | GAP-10/17 |
| schema compat fallbacks | gap | zod/JSON compat | — | §E rows 4-6 | passthrough/coerce/backfill instead of reject | GAP-18/19/20 |
| foreign subset gate loose | gap | subset gate | — | §E row 9 | LOOSE gate admits undeclared tools | GAP-21 |

Counts: current-layer 21 (§A 8 + §B 5 + §C 5 + §D 3; lane estimated 20 — rename row split out),
upstream-strict 9 (§E), gaps 12 (§F). Total data rows: 30 + 12.
