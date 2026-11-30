#!/usr/bin/env bash
set -euo pipefail

root=${BRIEFING_ROOT:-/root/briefing-v3}
anchor=$(bash "$root/scripts/weekly-anchor.sh")
"${BRIEFING_BIN:-$root/bin/briefing}" weekly --date "$anchor" --target test
exec "${BRIEFING_WEEKLY_POST_RUN:-/usr/local/bin/briefing-weekly-post-run.sh}" "$anchor"
