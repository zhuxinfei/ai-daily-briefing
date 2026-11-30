#!/usr/bin/env bash
set -euo pipefail

today=${1:-$(TZ=Asia/Shanghai date +%F)}
python3 -I -c 'from datetime import date, timedelta; import sys; today = date.fromisoformat(sys.argv[1]); print(today - timedelta(days=(today.weekday() + 1) % 7))' "$today"
