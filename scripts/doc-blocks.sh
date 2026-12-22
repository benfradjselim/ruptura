#!/usr/bin/env bash
# Prints the bash blocks written under one heading of a Markdown page, so a
# test runs the commands users read instead of a copy of them.
#   scripts/doc-blocks.sh <page.md> <heading text>
set -euo pipefail

page="$1" heading="$2"
blocks="$(awk -v want="$heading" '
  /^```/ && inside { inside = 0; next }
  inside { print; next }
  /^```bash/ && found { inside = 1; next }
  /^```/ { skipping = !skipping; next }
  /^#+ / && !skipping { title = $0; sub(/^#+ /, "", title); found = (title == want) }
' "$page")"
if [[ -z "$blocks" ]]; then
  echo "error: no bash block under \"$heading\" in $page" >&2
  exit 1
fi
printf '%s\n' "$blocks"
