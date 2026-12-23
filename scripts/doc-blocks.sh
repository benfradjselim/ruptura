#!/usr/bin/env bash
# Prints the bash blocks written under one heading of a Markdown page, so a
# test runs the commands users read instead of a copy of them. A third argument
# names another language, for example yaml.
#   scripts/doc-blocks.sh <page.md> <heading text> [language]
set -euo pipefail

page="$1" heading="$2" language="${3:-bash}"
blocks="$(awk -v want="$heading" -v fence="\`\`\`$language" '
  /^```/ && inside { inside = 0; next }
  inside { print; next }
  index($0, fence) == 1 && found { inside = 1; next }
  /^```/ { skipping = !skipping; next }
  /^#+ / && !skipping { title = $0; sub(/^#+ /, "", title); found = (title == want) }
' "$page")"
if [[ -z "$blocks" ]]; then
  echo "error: no $language block under \"$heading\" in $page" >&2
  exit 1
fi
printf '%s\n' "$blocks"
