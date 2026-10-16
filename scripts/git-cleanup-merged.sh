#!/usr/bin/env bash
# git-cleanup-merged.sh — reclaim branches and worktrees whose work already
# landed: a branch is retired when it has a MERGED pull request or its tip is
# contained in origin/main. Never touched: `main`, a branch with unpushed
# commits, a branch checked out in a dirty worktree, a branch without merge
# evidence. Dry-run by default; pass --apply to execute.
set -euo pipefail

APPLY=0
[[ "${1:-}" == "--apply" ]] && APPLY=1

cd "$(git rev-parse --show-toplevel)"
# Anchor to the MAIN worktree: the sweep may remove the worktree the caller is
# standing in, and a dead cwd would kill every later git call (observed on
# Windows: the caller's worktree remove fails and the cwd breaks mid-run).
main_root=$(git worktree list --porcelain | awk '/^worktree /{ print substr($0, 10); exit }')
cd "$main_root"
git fetch origin --prune --quiet
MAIN="origin/main"

say() { printf '%s\n' "$*"; }
retired=0
kept=0

pr_merged_oid() { # branch name -> head oid of the newest MERGED pull request
  gh pr list --head "$1" --state merged --limit 1 --json headRefOid --jq '.[0].headRefOid' 2>/dev/null |
    grep -E '^[0-9a-f]{40}$' || true
}
ancestor() { git merge-base --is-ancestor "$1" "$MAIN" 2>/dev/null; }
dirty() { [[ -n "$(git -C "$1" status --porcelain 2>/dev/null)" ]]; }
unpushed() {
  local u
  u=$(git rev-parse --abbrev-ref "$1@{upstream}" 2>/dev/null) || return 1
  [[ -n "$(git rev-list "$u..$1" 2>/dev/null)" ]]
}

wt_for() { # branch name -> worktree path (empty when not checked out)
  git worktree list --porcelain | awk -v ref="refs/heads/$1" '
    /^worktree / { w = substr($0, 10) }
    /^branch /   { if (substr($0, 8) == ref) print w }
  '
}

for b in $(git for-each-ref --format='%(refname:short)' refs/heads); do
  [[ "$b" == "main" ]] && continue
  reason=""
  oid=$(pr_merged_oid "$b" || true)
  if [[ -n "$oid" ]]; then
    if [[ -n "$(git rev-list "$oid..$b" 2>/dev/null)" ]]; then
      say "KEEP   $b (merged PR head is an ancestor; branch carries newer commits)"
      kept=$((kept + 1))
      continue
    fi
    reason="PR merged"
  elif ancestor "$b"; then reason="contained in origin/main"; fi
  if [[ -z "$reason" ]]; then
    say "KEEP   $b (no merge evidence)"
    kept=$((kept + 1))
    continue
  fi
  if unpushed "$b"; then
    say "KEEP   $b (unpushed commits)"
    kept=$((kept + 1))
    continue
  fi
  wt=$(wt_for "$b")
  if [[ -n "$wt" ]]; then
    if dirty "$wt"; then
      say "KEEP   $b (dirty worktree: $wt)"
      kept=$((kept + 1))
      continue
    fi
    say "RETIRE $b ($reason) + worktree $wt"
    if [[ $APPLY == 1 ]]; then
      if git worktree remove "$wt" 2>/dev/null; then
        git branch -D "$b" >/dev/null
      else
        say "SKIP   $b (worktree busy: $wt — close whatever uses it, then rerun)"
        kept=$((kept + 1))
        continue
      fi
    fi
  else
    say "RETIRE $b ($reason)"
    [[ $APPLY == 1 ]] && git branch -D "$b" >/dev/null
  fi
  retired=$((retired + 1))
done

for r in $(git for-each-ref --format='%(refname)' refs/remotes/origin | sed 's#^refs/remotes/origin/##' | grep -v -e '^HEAD$' -e '^main$'); do
  git show-ref --verify --quiet "refs/heads/$r" && continue
  oid=$(pr_merged_oid "$r" || true)
  if [[ -n "$oid" ]] && [[ -n "$(git rev-list "$oid..origin/$r" 2>/dev/null)" ]]; then
    say "KEEP   origin/$r (merged PR head is an ancestor; branch carries newer commits)"
    kept=$((kept + 1))
    continue
  fi
  if [[ -n "$oid" ]] || ancestor "origin/$r"; then
    say "RETIRE origin/$r (work landed)"
    [[ $APPLY == 1 ]] && git push origin --delete "$r" >/dev/null
    retired=$((retired + 1))
  else
    say "KEEP   origin/$r (no merge evidence)"
    kept=$((kept + 1))
  fi
done

# Detached worktrees (their branch was already deleted) whose HEAD is in main.
root=$(git rev-parse --show-toplevel)
while read -r path; do
  [[ "$path" == "$root" ]] && continue
  git -C "$path" symbolic-ref -q HEAD >/dev/null 2>&1 && continue
  head=$(git -C "$path" rev-parse HEAD 2>/dev/null || true)
  [[ -z "$head" ]] && continue
  if ancestor "$head" && ! dirty "$path"; then
    say "RETIRE detached worktree $path (HEAD contained in origin/main)"
    if [[ $APPLY == 1 ]]; then
      if ! git worktree remove "$path" 2>/dev/null; then
        say "SKIP   detached worktree $path (busy — nothing was removed)"
        kept=$((kept + 1))
        continue
      fi
    fi
    retired=$((retired + 1))
  else
    say "KEEP   detached worktree $path"
    kept=$((kept + 1))
  fi
done < <(git worktree list --porcelain | awk '/^worktree / { print substr($0, 10) }')

say "--- retired=$retired kept=$kept apply=$APPLY"
[[ $APPLY == 1 ]] || say "(dry run — pass --apply to execute)"
