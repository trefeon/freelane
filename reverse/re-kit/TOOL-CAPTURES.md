# Live tool-call captures (VPS lab, CLI 0.2.19 direct, 2026-10-07)

> Method: `reverse/mitm/VPS-LAB.md`. Runner `~/re-lab/tools/lab-capture.sh`
> (CODEBUFF_API_KEY env, transparent :443 redirect, redact addon, session
> DELETE + receipt per run). Caps `~/re-lab/caps/`, chmod 600, redaction
> audited (0 raw Bearer/token patterns, 32-61 `[REDACTED]` each). Auth =
> pool token-0 via authorized on-box read (token-1 control untouched);
> proxy DB/request counters untouched (direct CLI runs bypass proxy).

## Models captured (6; upstream daily 20/20 spent, reset 08:00 UTC)

| Run | Model | Admission | Turn | Result |
|---|---|---|---|---|
| default | MiMo 2.6 Flash | 409 → 200 | START/chat x2/FINISH | completed (2 steps) |
| m-7e20 | GLM 5.3 Flash | 200 first-try | full turn | completed |
| m-9a7e | Solar Pro 4 | 200 | `run_terminal_command` SYNC `date` executed | completed (3) |
| m-22ff x2 | Space Bunny Alpha | 200 | — | FAILED both (upstream 429, then session_superseded auto-refund) |
| m-a273 | Laguna S 2.1 | 200 | `date` called 8x loop | completed (3) |

Blocked to reset: DeepSeek V4.1 (15), Solar Mini 4 (5).
Resume: `LAB_CLI_TOKEN=$(cat ~/.lab-token-0) ~/re-lab/tools/lab-capture.sh <m-key>`.

## Wire facts (uniform, all 6)

- Identical 16 tools to every model (read_files, str_replace, write_file,
  run_terminal_command, code_search, glob, list_directory, write_todos,
  web_search, read_url, ask_user, suggest_followups, gravity_index,
  render_ui, skill, report_project_profile). NO `strict` field anywhere;
  `tool_choice` auto → required. Chat model = opaque per-fetch handle
  (`fbm1.*` bound to catalog fetchId) — never a public model id.
- Admission 200 carries the LIVE price table (MiMo 10, GLM 10,
  DeepSeek 15/25 peak, SolarMini 5, SolarPro 0 promo, Bunny 0, Laguna 0)
  + `resetTimeZone America/New_York` + 20/day VPN-note.
- Hard-won: Bun ignores `HTTP(S)_PROXY` (transparent REDIRECT required);
  `credentials.json` authToken never loads headless (env bypass);
  `FREEBUFF_MODE=true` required; slot limit 1 (DELETE between runs;
  `/exit` does NOT delete); DELETE shape = `DELETE /session` +
  `x-freebuff-instance-id` → `{ended, freebucksRefund}`.

## Behavior vs vendor docs (`VENDOR-TOOLS.md`)

- CONFIRMED: uniform tool surface (no per-model schema dialect on the
  FreeBuff wire — vendor differences are server-side); server-side
  MALFORMED/UNKNOWN counters exist for a reason (Laguna looped `date`
  8x — matches MiMo/Solar "may hallucinate params" warnings).
- No strict anywhere on the wire (matches: CLI never sends strict;
  strict:true lives client-side only).
- Bunny 429 + superseded-refund: upstream-side pressure, not a
  translation defect. Laguna S 2.1 (unlisted model!) serves tools fine.
