# CLI auth and login (source: `freebuff/` vendor clone @ `78a7ab4`, 2026-09-10 — pin-era snapshot; line numbers may have drifted, pins authoritative)

CLI data only. Key and header *names* only; no values recorded anywhere.

## Flow

1. Startup: `cli/src/index.tsx` parses args. `command === 'login'` runs
   `runPlainLogin()` (`cli/src/login/plain-login.ts`) pre-TUI and returns.
   Otherwise `setApiClientAuthToken(getAuthToken())`, then the TUI renders
   `LoginModal` while unauthenticated.
2. Fingerprint: `getFingerprintId()` (`cli/src/utils/fingerprint.ts`).
3. Code: `generateLoginUrl(via)` (`cli/src/login/login-flow.ts`,
   `via: 'modal' | 'plain_command'`) calls
   `CodebuffApiClient.loginCode()` → `POST /api/auth/cli/code`,
   body `{fingerprintId}`, `includeAuth: false` →
   `{loginUrl, fingerprintHash, expiresAt}`. Base URL `LOGIN_WEBSITE_URL`
   (`cli/src/login/constants.ts`): `IS_FREEBUFF` selects `FREEBUFF_WEB_URL`
   (localhost:3002 in dev, else `NEXT_PUBLIC_FREEBUFF_APP_URL` or prod).
4. Present: headless prints the URL (`plain-login.ts`); TUI shows
   `cli/src/components/login-modal.tsx` via `useFetchLoginUrl`
   (`cli/src/hooks/use-fetch-login-url.ts`); ephemeral state in
   `useLoginStore` (`cli/src/state/login-store.ts`).
5. Poll: `pollLoginStatus()` (`login-flow.ts`): 5s interval, 5min timeout,
   401 silent, other errors logged, network errors retried, abort via
   `shouldContinue` → `GET /api/auth/cli/status`
   (`?fingerprintId&fingerprintHash&expiresAt`), `includeAuth: false`.
   Modal driver: `cli/src/hooks/use-login-polling.ts`.
6. Persist: headless → `saveUserCredentials(user)` + identify + LOGIN event.
   Modal → `handleLoginSuccess` → `useLoginMutation`
   (`cli/src/hooks/use-auth-query.ts`: save + `validateApiKey`) →
   `handleLoginSuccess` (`cli/src/hooks/use-auth-state.ts`: set user, reset
   login state, reset client).
7. Token order: `getAuthTokenDetails()` (`cli/src/utils/auth.ts`) —
   `credentials.authToken` first, else `CODEBUFF_API_KEY` env.
   `hasAuthCredentials()` / `getAuthToken()` wrap it.
8. Logout: `/logout` | `signout` (`cli/src/commands/command-registry.ts`) →
   stop active run → `useLogoutMutation` → on settled: reset login state,
   `setUser(null)`, `setIsAuthenticated(false)`. `logoutUser()`
   (`utils/auth.ts`): best-effort `POST /api/auth/cli/logout`
   `{userId, fingerprintId, fingerprintHash}` with Bearer, then
   `clearUserCredentials()` unconditionally; always returns true.

## Persistence

- `<configDir>/credentials.json` (`cli/src/utils/config-dir.ts`,
  `cli/src/utils/auth.ts`). Top-level `default` key →
  `{id?, name, email, authToken, fingerprintId?, fingerprintHash?, credits?}`.
  Sibling keys preserved on write; dead `chatgptOAuth` pruned.
  `clearUserCredentials()` removes `default`, unlinks the file when empty.
- `<configDir>/freebuff-instance-owner.json` → `{instanceId, pid}`
  (`cli/src/utils/freebuff-instance-owner.ts`:
  `recordFreebuffInstanceOwner`,
  `isFreebuffInstanceOwnedByDeadLocalProcess` via `kill(pid, 0)` / EPERM).
- Ephemeral: `useLoginStore`
  (`{loginUrl, fingerprintId, fingerprintHash, expiresAt, ...}`).

## Headers and params the CLI layer sets (names only)

- `Authorization: Bearer` by default (`cli/src/utils/codebuff-api.ts`,
  `cli/src/utils/freebuff-session-api.ts`); lowercase `authorization: Bearer`
  in `sponsored-proposal-api.ts` and `use-dock-panel.ts` (`GET /api/v1/ads/policy`).
- `Cookie: next-auth.session-token` (opt-in `includeCookie`, legacy).
- `Content-Type: application/json` when a body is present.
- Session trio via shared consts: instance header on GET/DELETE, compact
  header `= '1'` on GET, model header on POST.
- Login code body `{fingerprintId}`; status query
  `fingerprintId/fingerprintHash/expiresAt`; logout body
  `{userId, fingerprintId, fingerprintHash}`.
- Login endpoints send `includeAuth: false`; everything else Bearer-default.

## Steal map

| Vendor file | Porter copies |
|---|---|
| `cli/src/login/login-flow.ts` | Poll loop shape (5s/5min, 401-tolerant, `via` tag, STARTED/FAILED/TIMEOUT/ABORTED funnel) |
| `cli/src/utils/codebuff-api.ts` | Endpoint paths, login shapes, `includeAuth: false` vs Bearer-default split |
| `cli/src/utils/auth.ts` | `credentials.json` schema, `default`-key merge/clear, credentials-before-env order |
| `cli/src/utils/config-dir.ts` | `~/.config/manicode[-env]` rule |
| `cli/src/utils/freebuff-instance-owner.ts` | `{instanceId, pid}` owner file + liveness check |
| `cli/src/hooks/use-auth-query.ts` | Validate-then-persist, logout reset ordering |
| `cli/src/commands/command-registry.ts` | `/logout` teardown order |
| `cli/src/login/constants.ts` | `IS_FREEBUFF` URL switch, dev/prod host rule |

## Freshness check 2026-09-18 (stamp unchanged)

Verified against `78a7ab4..e2b911eca`: the delta touches `cli/src/utils/auth.ts`
(0600 file / 0700 dir permission hardening only — no endpoint, shape, header,
or order change) and adds an `enabled`/`skipAuth` gate to
`use-auth-query.ts`/`use-auth-state.ts` (TUI query plumbing, not the login
flow). Endpoints, bodies, headers, persistence schema, and teardown order
above are unchanged, so the `78a7ab4` stamp stays.
