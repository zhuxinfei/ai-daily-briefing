#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STATE_BRANCH="${STATE_BRANCH:-automation-state}"
STATE_REF="refs/heads/$STATE_BRANCH"
BASELINE="$(git -C "$ROOT_DIR" rev-parse --path-format=absolute --git-path briefing-state-baseline)"
rm -f "$BASELINE"
WORKTREE_DIR="$(mktemp -d)"

cleanup() {
  git -C "$ROOT_DIR" worktree remove --force "$WORKTREE_DIR" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "[state] restore branch: ${STATE_BRANCH}"

remote_tip=$(git -C "$ROOT_DIR" ls-remote --heads origin "$STATE_REF")
if [[ -z "$remote_tip" ]]; then
  echo "[state] branch does not exist yet, skipping restore"
  printf '%s %s\n' "$STATE_REF" absent > "$BASELINE"
  exit 0
fi

git -C "$ROOT_DIR" fetch --depth=1 origin "$STATE_REF"
restored=$(git -C "$ROOT_DIR" rev-parse FETCH_HEAD)
git -C "$ROOT_DIR" worktree add --detach "$WORKTREE_DIR" "$restored" >/dev/null

restore_path() {
  local rel="$1"
  local src="$WORKTREE_DIR/$rel"
  local dst="$ROOT_DIR/$rel"

  if [ ! -e "$src" ]; then
    return 0
  fi

  rm -rf "$dst"
  mkdir -p "$(dirname "$dst")"
  cp -R "$src" "$dst"
  echo "[state] restored $rel"
}

restore_glob() {
  local pattern="$1"
  local match
  shopt -s nullglob
  for match in "$WORKTREE_DIR"/$pattern; do
    local rel="${match#"$WORKTREE_DIR"/}"
    local dst="$ROOT_DIR/$rel"
    rm -rf "$dst"
    mkdir -p "$(dirname "$dst")"
    cp -R "$match" "$dst"
    echo "[state] restored $rel"
  done
  shopt -u nullglob
}

restore_path "data/briefing.db"
restore_path "data/sent_urls.txt"
restore_path "data/sent_github_repos.json"
restore_path "data/sent_titles.txt"
restore_path "data/images/cards"
restore_path "daily"
restore_path "docs"
restore_glob "data/slack-payload-*.json"
restore_glob "data/slack-weekly-payload-*.json"
restore_glob "data/feishu-daily-card-*.json"
restore_glob "data/feishu-weekly-card-*.json"

printf '%s %s\n' "$STATE_REF" "$restored" > "$BASELINE"
