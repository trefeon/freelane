#!/usr/bin/env bash
# Throwaway: runs the exact CI job steps for the keyless-skeleton PR on a
# Linux box, because the repo's `runs-on: ubuntu-latest` jobs are blocked by an
# account billing limit on GitHub-hosted runners (a `runs-on: self-hosted`
# probe on the same account succeeds, so the block is GitHub-hosted-specific).
# Same commands, same order, same env as .github/workflows/ci.yml.
set -uo pipefail

REF=feat/keyless-lane-skeleton
WORK=${WORK:-$HOME/ci-mirror-lane0}
FAILED=0

step() { printf '\n=== %s ===\n' "$1"; }
check() {
  local name=$1; shift
  if "$@"; then printf 'PASS %s\n' "$name"; else printf 'FAIL %s\n' "$name"; FAILED=1; fi
}

rm -rf "$WORK"
mkdir -p "$WORK"
cd "$WORK" || exit 1
# The repo is private to this account: an unauthenticated HTTPS clone cannot
# see the branch. `gh repo clone` uses the machine's own gh credentials.
gh repo clone trefeon/freelane-proxy repo -- --depth 1 --branch "$REF" || exit 1
cd repo || exit 1
echo "HEAD: $(git rev-parse HEAD)"
step "go version"
go version

step "Format (gofmt)"
check "gofmt" bash -c 'test -z "$(gofmt -l backend)"'

step "Build"
check "go build" go build ./backend/...

step "Test (-race, 10m)"
check "go test -race" env -u AUTH_TOKENS -u ADMIN_TOKEN \
  go test -race -timeout 10m ./backend/...

step "Verify modules"
check "go mod verify" go mod verify

step "golangci-lint"
if command -v golangci-lint >/dev/null 2>&1; then
  echo "version: $(golangci-lint --version)"
  check "golangci-lint run" golangci-lint run ./backend/...
else
  printf 'SKIP golangci-lint (not installed on this host)\n'
fi

step "frontend"
cd frontend || exit 1
check "npm ci" npm ci
check "npm run check" npm run check
check "npm run lint" npm run lint
check "npm run format:check" npm run format:check
check "npm run build" npm run build
cd ..

step "Verify committed dashboard bundle is fresh"
check "dist freshness" git diff --exit-code -- backend/internal/dashboard/dist

printf '\n=== RESULT: %s ===\n' "$([ $FAILED -eq 0 ] && echo ALL-PASS || echo FAILURES)"
exit $FAILED