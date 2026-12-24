#!/usr/bin/env bash
# Runs the commands of site/docs/community/contributing.md on a clone of this
# commit.
set -euo pipefail

# shellcheck source=scripts/lib/docs-guide.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/docs-guide.sh"

clone="s|https://github.com/benfradjselim/ruptura.git|$repo_root ruptura|"
cd "$work"
step community/contributing.md "Development setup" "$clone"
cd ruptura/workdir
step community/contributing.md "Test coverage requirement"
note "all passed"
