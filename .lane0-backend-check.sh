#!/usr/bin/env bash
# Throwaway: re-runs only the backend CI steps in the existing mirror clone and
# prints one PASS/FAIL line per gate, so a failure is nameable.
set -uo pipefail
WORK=${WORK:-$HOME/ci-mirror-lane0}
cd "$WORK/repo" || exit 1
echo "HEAD: $(git rev-parse HEAD)"
FAILED=0
check() {
  local name=$1; shift
  if "$@" >/tmp/lane0-$name.log 2>&1; then
    printf 'PASS %s\n' "$name"
  else
    printf 'FAIL %s (log: /tmp/lane0-%s.log)\n' "$name" "$name"
    FAILED=1
    tail -40 "/tmp/lane0-$name.log"
  fi
}

if test -z "$(gofmt -l backend)"; then printf 'PASS gofmt\n'; else printf 'FAIL gofmt\n'; gofmt -l backend; FAILED=1; fi
check build go build ./backend/...
check test-race env -u AUTH_TOKENS -u ADMIN_TOKEN go test -race -timeout 10m ./backend/...
check mod-verify go mod verify
if command -v golangci-lint >/dev/null 2>&1; then
  echo "golangci-lint: $(golangci-lint --version)"
  check golangci-lint golangci-lint run ./backend/...
else
  printf 'SKIP golangci-lint (not installed)\n'
fi
printf 'RESULT %s\n' "$([ $FAILED -eq 0 ] && echo ALL-PASS || echo FAILURES)"
exit $FAILED