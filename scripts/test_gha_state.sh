#!/usr/bin/env bash
# Offline test: all Git remotes are temporary local repositories.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export GIT_AUTHOR_NAME='State test' GIT_COMMITTER_NAME='State test'
export GIT_AUTHOR_EMAIL='test@example.test' GIT_COMMITTER_EMAIL='test@example.test'
export STATE_BRANCH=automation-state
remote="$scratch/remote.git"
a="$scratch/a"
b="$scratch/b"
git init -q --bare --initial-branch=main "$remote"
git clone -q "$remote" "$a"
mkdir -p "$a/scripts" "$a/data"
cp "$root"/scripts/gha_{restore,save}_state.sh "$a/scripts/"
git -C "$a" add scripts
git -C "$a" commit -qm 'seed fixtures'
git -C "$a" push -q origin HEAD:main
git clone -q "$remote" "$b"

restore() { bash "$1/scripts/gha_restore_state.sh"; }
save() { bash "$1/scripts/gha_save_state.sh"; }

# The save step may run after a failed restore, but must not publish defaults.
if save "$b"; then
  echo 'save unexpectedly worked without a successful restore' >&2
  exit 1
fi

# Both runners see no snapshot; only one can publish the first copy.
restore "$a"
restore "$b"
mkdir -p "$b/data"
printf 'first\n' > "$a/data/sent_urls.txt"
printf 'stale\n' > "$b/data/sent_urls.txt"
save "$a"
if save "$b"; then
  echo 'save unexpectedly replaced a new snapshot' >&2
  exit 1
fi

# Both restore the same existing commit. A stale save must not overwrite it.
restore "$a"
restore "$b"
test "$(<"$b/data/sent_urls.txt")" = first
printf 'newer\n' > "$a/data/sent_urls.txt"
printf 'stale\n' > "$b/data/sent_urls.txt"
save "$a"
if save "$b"; then
  echo 'save unexpectedly overwrote a newer snapshot' >&2
  exit 1
fi
test "$(git --git-dir="$remote" show "$STATE_BRANCH:data/sent_urls.txt")" = newer

git -C "$b" remote set-url origin "$scratch/nonexistent.git"
if restore "$b" || save "$b"; then
  echo 'failed restore unexpectedly left a valid save baseline' >&2
  exit 1
fi
printf 'PASS: first snapshot, stale snapshot refusal, failed restore\n'
