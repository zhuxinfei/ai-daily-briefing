#!/usr/bin/env bash
# Wait for the Pages deployment for this exact site commit, not an older run.
set -euo pipefail

repo=${1:?missing site repository}
sha=${2:?missing site commit}
deadline=$((SECONDS + 360))
while (( SECONDS < deadline )); do
  if result=$(gh run list --repo "$repo" --workflow pages.yaml --commit "$sha" --event push \
      --limit 1 --json status,conclusion --jq '.[0] | [.status, .conclusion] | join(":")'); then
    case "$result" in
      completed:success) exit 0 ;;
      completed:*) echo "Pages deployment did not succeed ($result); notification not sent" >&2; exit 1 ;;
    esac
  fi
  sleep 10
done
echo "Pages deployment was not confirmed in time; notification not sent" >&2
exit 1
