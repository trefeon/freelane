# CLI overview (source: `freebuff/` vendor clone @ `e2b911eca`, 2026-09-18 — pin-era snapshot; line numbers may have drifted, pins authoritative)

Scope: CLI data only (`upstream/freebuff/cli/`, `upstream/freebuff/freebuff/`).
Transport internals (`packages/`, `common/`, `sdk/`) are out of scope; named as imports where the CLI touches them.

## What it is

Terminal-first agentic coding client (OpenTUI React). Same codebase ships two
binaries: `codebuff` and `freebuff`. The `IS_FREEBUFF` build flag
(`cli/src/utils/constants.ts`, true when `FREEBUFF_MODE=true`) flips branding,
slash-command set, picker, quota display, and ads.

## Tree

- `cli/src/entry.ts` — binary entry. Broker-invocation check, else `./index`.
- `cli/src/index.tsx` — startup. `parseArgs()` (`cli/src/cli-args.ts`):
  `login` command runs headless login pre-TUI and exits; otherwise the TUI boots.
- `cli/src/app.tsx` — authed shell. Owns one `useFreebuffSession` instance,
  routes landing / chat / superseded screens.
- `cli/src/chat.tsx` — chat surface (70KB). Session-ended and takeover UI;
  session ops delegated to hooks.
- `cli/src/login/` — device-code flow (`login-flow.ts`, `plain-login.ts`,
  `constants.ts`, `utils.ts`).
- `cli/src/commands/` — slash registry + router (`command-registry.ts`,
  `router.ts`, `reasoning.ts`) plus `byok.ts` (`/byok select`: run a
  third-party connection directly, bypassing Freebuff admission).
- `cli/src/hooks/` — `use-freebuff-session.ts` (poll machine),
  `use-send-message.ts` (submit path), `use-auth-query.ts`,
  `use-auth-state.ts`, `use-login-polling.ts`, `use-fetch-login-url.ts`.
- `cli/src/state/` — `login-store.ts`, `freebuff-session-store.ts`,
  `freebuff-model-store.ts`.
- `cli/src/utils/` — `codebuff-api.ts`, `freebuff-session-api.ts`,
  `polling-backoff.ts`, `auth.ts`, `config-dir.ts`, `fingerprint.ts`,
  `freebucks.ts`, `exit-cleanly.ts`, plus display helpers. New since 0.0.172:
  `byok.ts` (selected-connection resolve), `agent-dir-trust.ts`,
  `sponsored-cli-capability.ts`.
- `cli/src/components/` — picker, landing, banners, login modal, ads.
- `cli/src/data/slash-commands.ts` — command catalog with
  `FREEBUFF_REMOVED` / `FREEBUFF_ONLY_COMMAND_IDS` filters.
- `cli/scripts/build-binary.ts` — binary recipe. `freebuff/` — npm wrapper.

## Run modes

- `login` arg: headless device-code login, no TUI.
- TUI: `LoginModal` when unauthenticated; landing picker when authed without
  a live slot; chat when a slot is held.
- `/byok select <name>`: subsequent runs use that third-party connection —
  no Freebuff session, no quota display.

## Env / config key names (values never recorded)

`FREEBUFF_MODE`, `CODEBUFF_API_KEY`, `FREEBUFF_CONFIG_DIR` (absolute-only
override), `NEXT_PUBLIC_CODEBUFF_APP_URL`,
`NEXT_PUBLIC_FREEBUFF_APP_URL`, `NEXT_PUBLIC_CB_ENVIRONMENT`,
`CODEBUFF_CLI_VERSION`. Config dir `~/.config/manicode[-<env>]`
(`cli/src/utils/config-dir.ts`).

## Build and publish

- `bun build src/entry.ts --compile --production --target=<bunTarget>`
  (`cli/scripts/build-binary.ts`), `--define` for `NODE_ENV`,
  `CODEBUFF_IS_BINARY`, `CODEBUFF_CLI_VERSION`, `CODEBUFF_CLI_TARGET`,
  `FREEBUFF_MODE` plus `NEXT_PUBLIC_*` passthrough. Targets: linux
  x64/arm64, darwin x64/arm64, win32 x64. `tree-sitter.wasm` copied next to
  the binary; OpenTUI native bundle prepared; `prebuild-agents.ts` + sdk
  build run first.
- Wrapper: `freebuff/cli/build.ts` runs
- npm layout `freebuff/cli/release/`: package `freebuff` `0.0.178`,
  `bin freebuff -> index.js`, `createLauncher` wrapper, os darwin/linux/win32,
  cpu x64/arm64.
- Release: `freebuff/cli/release.ts` curl-dispatches `freebuff-release.yml`
  (`version_type`, `checkout_ref`). Contract in `freebuff/SPEC.md` (§§1/8/9);
  `freebuff/cli/smoke-test.test.ts` gates version, branding, mode-flag
  exclusion, title screen.

## Companion docs

- `CLI-AUTH-LOGIN.md` — login, credentials, headers.
- `CLI-WIRE-PROTOCOL.md` — sessions, metadata, timers, errors.
- `CLI-MODELS-QUOTAS.md` — picker, quotas, Freebucks, ads.
- `CLI-PORT-MAP.md` — file-by-file steal map + refresh procedure.
