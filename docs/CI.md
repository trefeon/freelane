# CI runners

Every job in `.github/workflows/` runs on **self-hosted** runners, not on
GitHub-hosted `ubuntu-latest`.

```
runs-on: [self-hosted, Linux, X64, freelane-ci]
```

## Why

This repository is **private**. GitHub's Actions billing is free for public
repositories and for self-hosted runners, but private-repository usage on
GitHub-hosted runners draws on the account quota and then bills. With the
account's Actions billing in a failed-payment / spending-limit state, every
GitHub-hosted job is stopped before a runner is ever assigned:

> The job was not started because recent account payments have failed or your
> spending limit needs to be increased.

Self-hosted minutes are free, so routing to a self-hosted runner removes the
dependency on the account's billing state entirely.

There is no label workaround for the hosted side: adding `ubuntu-latest` as a
custom label on a self-hosted runner does **not** receive `ubuntu-latest` jobs
— GitHub resolves the hosted label before runner matching. The workflow YAML
has to say `self-hosted`.

## The runners

Two runners, `freelane-ci-1` and `freelane-ci-2`, registered to **this
repository only** (not the account, not the org), each carrying the default
`self-hosted,Linux,X64` labels plus the custom `freelane-ci`.

They run on the owner's Linux host (4 vCPU / 15 GB), which is why the count is
two: enough for `ci.yml`'s `test` and `frontend` jobs to overlap after the
`changes` filter, without thrashing the box.

Host requirements, all verified on that machine:

| Need | Used by | Present |
|---|---|---|
| `gcc` / `make` (cgo) | `-race` builds in `ci.yml`, `verify-tag.yml` | yes |
| `passwordless sudo` | `npx playwright install --with-deps` in `e2e.yml` | yes |
| `docker` group + QEMU binfmt | `docker/build-push-action` multi-arch (`linux/amd64`, `linux/arm64`) in `release.yml` | yes |
| Go / Node toolchains | `actions/setup-go`, `actions/setup-node` download into the runner's own tool cache | yes |
| ~10 GB free disk | tool cache, `_work`, Playwright browsers | yes |

## Operating the runners

Both listeners are `systemd --user` units with `Restart=always`, and lingering
is enabled, so they survive logout and reboot without a login session:

```sh
systemctl --user list-units 'actions-runner-*'
systemctl --user restart actions-runner-1.service
journalctl --user -u actions-runner-1.service -n 100 --no-pager
```

Registration state, and what to do when GitHub says the runner is offline:

```sh
gh api repos/<owner>/freelane-proxy/actions/runners --jq \
  '.runners[] | "\(.name)\t\(.status)\t\(.labels|map(.name)|join(","))"'
```

A runner that shows `offline` is either stopped on the host or was
unregistered. To rebuild from scratch (destructive — it removes every local
runner directory and both registrations):

```sh
# 1. unregister both runners from GitHub
for id in $(gh api repos/<owner>/freelane-proxy/actions/runners \
              --jq '.runners[] | select(.name|startswith("freelane-ci")) | .id'); do
  gh api --method DELETE "repos/<owner>/freelane-proxy/actions/runners/$id"
done

# 2. on the runner host: re-fetch, re-register, re-install the units
#    (token is read from stdin, never passed as an argument or written down)
gh api --method POST \
  repos/<owner>/freelane-proxy/actions/runners/registration-token --jq .token \
  | ssh <runner-host> 'COUNT=2 bash ~/rebuild-runners.sh'
ssh <runner-host> 'bash ~/install-runner-services.sh'
```

## Job timeouts are host-paced, not hosted-paced

The `timeout-minutes` values here are sized for a 4-vCPU home box, not for
GitHub-hosted `ubuntu-latest`. Measured on the first real run after the
switch, with a cold Go/npm cache:

| Job | Hosted budget | Needed | Now |
|---|---|---|---|
| `ci.yml` `lint` | 10 | ~11 (cold `golangci-lint` compile) | 30 |
| `ci.yml` `test` | 20 | ~16 | 40 |
| `ci.yml` `frontend` | 15 | ~16 (cold `npm ci` + svelte-check) | 40 |
| `verify-tag.yml` `test`/`frontend` | 20 | same as ci | 40 |
| `e2e.yml` `spa` | 20 | >35 (18 specs × up to 3 retries, 1 worker) | 90 |
| `release.yml` `release` | 20 | GoReleaser cross-builds | 45 |
| `release.yml` `docker` | 20 | multi-arch under QEMU | 60 |

A cancelled job also loses its cache save, so a too-tight budget makes the
NEXT run slower too. Warm runs are several minutes quicker.

`e2e.yml` is the exception that proves the rule: `playwright.config.ts` sets
`retries: process.env.CI ? 2 : 0` and `workers: 1`, so a flaky spec costs
three attempts across 18 spec files on one worker. Its budget is deliberately
generous, and the workflow is off the PR path (main / tags / dispatch) so the
merge gate pays nothing for it.

## What changes for contributors

- PRs from forks do not run here: the runners are repository-scoped, and
  `pull_request` from a fork gets no runner.
- Build and test time is longer than on a hosted 4-core runner when two jobs
  overlap; expect the `-race` suite to dominate.
- Anything the workflow executes runs on the owner's machine with that user's
  privileges and Docker access. That is the trade for free minutes, and it is
  why the runners are scoped to this single-owner repository.