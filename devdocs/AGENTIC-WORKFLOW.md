# Agentic workflow

How multi-agent work runs in this repo. Distilled from 2026-09-08 session
verdicts and lessons; each practice names the pain it answers.

## 1. Same domain = one shared tree + explicit file ownership

Pain: parallel subagents on one tree clobbered each other (uncommitted
dashboard edits lost) — but defaulting to one-worktree-per-agent made even
same-feature work slow and hard to integrate.
Practice: many subagents share ONE tree (one checkout + branch) when editing
the same domain (same feature area): each lane declares its file set and
messages siblings via `hub` before touching shared files (`server`,
contract surfaces); the coordinator integrates serially. Split to
one-worktree-per-agent only when domains differ or clobber risk is real
(unrelated areas, sweeping refactors).
Lanes editing frontend run `npm run check` and `npm run build` to update
`backend/internal/dashboard/dist` before PR completion. In multi-agent parallel
lanes touching `frontend/`, the integrating lane performs the final `npm run build`
rebuild + commit of `dist`. Never mutate the shared checkout except on explicit
user allow; it carries uncommitted user work. Never build a deploy from a dirty
checkout — use the acerblue `/tmp` worktree pattern (`AGENTS.md` §4).

## 2. Classify drift BEFORE refreshing baselines

Pain: refreshing the baseline first makes `review-wire-drift.sh` report
all-SAME against the new anchors and hides FUNCTIONAL rows; CRLF checkouts
fake drift in LF-normalized `snapshots.json`.
Order: `sync-upstream.sh --check` (read-only) → `review-wire-drift.sh`
classify → refresh pins/baseline → `check-upstream.sh` (canonical parity proof)
→ full tests + dist rebuild. LF-normalize before comparing hashes. Merge drift
PRs serially wire → registry → dashboard with green CI between each. Pins live
in `scripts/vendor-version.txt` + `backend/internal/wirefacts/testdata/wire/snapshots.json` — read them there, never hardcode a SHA here.

## 3. Tiered dashboard verification (fast audits vs visual overhauls)

Pain: e2e-green agents shipped truncation, overflow, and unequal boxes; yet
forcing 52 manual screenshots and full e2e runs on simple audits or bugfixes
completely stalls developer velocity.
Practice:
- **Fast Audit / Code Review**: Inspect `.svelte` components, check Svelte 5
  runes (`$state`, `$derived`, `$props`), and run `npm run check` (typecheck in ~3s).
  No screenshot harness or heavy e2e runs needed.
- **Component / Functional Fixes**: Run `npm run check`, `npm run lint`, and targeted
  e2e spec if touching interactive flows (`npm run test:e2e -- e2e/target.spec.ts`).
- **Major Visual Redesigns Only**: Capture Playwright screenshots at 1600 / 1280 / 390
  viewport widths when explicitly changing grid layouts or design systems.
- Build dist (`npm run build`) before final commit to keep `dist/` fresh for CI.

## 4. Secret hygiene as a hard gate

Pain: a pooled test key and the dashboard password once leaked into a chat
transcript (rotation required).
Gate: never take passwords/keys into subagent transcripts; test live with
user-provided keys only, then rotate; never commit secrets/`reference/`/devdocs;
pre-push scan per `public-repo-publish-hygiene` (gitleaks + trufflehog); GitHub
push protection stays on. Agents must NOT self-scan by reading credential files.

## 5. Merge / CI resilience

Pain: transient `gh merge` 502s, BEHIND blocks, wall-clock flakes, AV blocks.
Protocol: 502 on merge usually started a background merge — poll state before
retrying; BEHIND `mergeStateStatus` blocks squash — `gh pr update-branch`
(no `--merge` flag here) + re-green, merges run serially; a lone FAIL with
greens around it is note-and-move-on after 2 reruns, and any pool failure is
first reproduced on pristine `main`; `archtest.test.exe` access-denied is the
Windows AV block — hand-verify via import grep, CI Linux is proof.
Triage CI blocker-first (build > lint > types > tests) and never claim green
without a fresh run.

## 6. Domain Isolation & Fast-Audit Protocol

Pain: treating the monorepo as a single unit forced agents to run the entire
Go test race suite and all 18 Playwright specs for simple audits, stalling
progress for minutes per turn.

Practice: scope every task to its specific functional zone:

### Zone 1: Dashboard UI (`frontend/src/`)
- **Fast Audit / Code Review**: Read target page in `frontend/src/lib/pages/`
  and run `npm --prefix frontend run check` (~3s).
- **Interactive Verification**: Run only the targeted spec (`npx --prefix frontend playwright test e2e/<spec>.spec.ts`). Do NOT run all 18 specs.
- **Build**: Run `npm --prefix frontend run build` before commit. CI's path
  filter automatically bypasses Go race tests, CodeQL, and Go lint in ~3s.

### Zone 2: Gateway & Session Pool (`backend/internal/`)
- **Package-Level Audit**: Test only the affected package (`go test -v ./backend/internal/<pkg>/...` in ~1s).
- **Concurrency / Mutex Edits**: Run `go test -race ./backend/internal/<pkg>/...` locally only if touching mutex/channels in `pool` or `session`.
- CI automatically bypasses frontend e2e and Playwright download in ~3s.

### Zone 3: Upstream Parity & Wire Drift (`scripts/`, `wirefacts/`)
- **Instant Export Check**: Run `bash scripts/drift-exact.sh` (read-only, ~3s).
- **UI Picker Drift**: Run `bash scripts/drift-tui.sh`.
- **Regenerate Catalogs**: Run `go generate ./backend/...`.

### Zone 4: Configuration & Infra (`config/`, `.env`)
- Verify config loading via `go test ./backend/internal/config/...` (<1s).

### Post-Merge Hygiene
Whenever a PR merges:
1. Return to `main`: `git checkout main`.
2. Sync with remote: `git fetch origin --prune && git pull origin main`.
3. Delete local branch: `git branch -D <branch>`.
4. Never leave dangling feature branches locally.

## Skill table

Have locally — use, do not install:

| Need | Skill | Location |
|---|---|---|
| Lanes | using-git-worktrees / worktrees / orca-workspace-protocol | `~/.agents/skills/` / opencode / managed |
| Fan-out | dispatching-parallel-agents / subagent-driven-development / executing-plans | `~/.agents/skills/` |
| Evidence | verification-before-completion / pr-status-triage | `~/.agents/skills/` |
| Invariants/TDD | tdd / test-driven-development / golang-testing / golang-security | `~/.agents/skills/` |
| Debug | systematic-debugging / diagnosing-bugs | `~/.agents/skills/` |
| E2E/visual | webapp-testing / web-design-reviewer / agent-browser | `~/.agents/skills/` |
| Frontend | frontend-design / svelte5-best-practices / svelte-code-writer | `~/.agents/skills/` |
| Review | code-review / quality-code-review / receiving-code-review | `~/.agents/skills/` |
| Secrets | public-repo-publish-hygiene (managed) / security-review / git-guardrails-claude-code | managed / opencode / `~/.agents/skills/` |
| Merge | resolving-merge-conflicts / finishing-a-development-branch / git-workflow | `~/.agents/skills/` |
| Docs | update-docs / find-docs / adr-skill / write-guide | `~/.agents/skills/` |

Install (into `~/.agents/skills/`, never the repo; audit SKILL.md first):

| Need | Skill | Install |
|---|---|---|
| Runner-side visual regression (`toHaveScreenshot`, masking, baselines) | testdino-hq/playwright-skill | `npx skills add testdino-hq/playwright-skill` |
| Secret scanning CLI | GitGuardian/agent-skills (ggshield) | `npx skills add GitGuardian/agent-skills` |
| Contract tests (`can-i-deploy`) | contract-test-validator | `npx skills add jeremylongshore/claude-code-plugins-plus-skills --skill contract-test-validator --agent claude-code` |

Deliberately not installed: upstream-drift (project scripts ARE the skill);
docs-as-code (covered by update-docs/find-docs/adr-skill above).
