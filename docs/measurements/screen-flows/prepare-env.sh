#!/usr/bin/env bash
set -euo pipefail

# Make globally installed Playwright resolvable by Node ESM (`import 'playwright'`)
# from any scaffolded bench workspace under ${TMPDIR:-/tmp}, without touching
# the repo or either arm's skill directory.
GLOBAL_ROOT="$(npm root -g)"
PW_SRC="$GLOBAL_ROOT/playwright"
if [ ! -d "$PW_SRC" ]; then
  echo "playwright not found at $PW_SRC" >&2
  exit 1
fi

TMP_BASE="${TMPDIR:-/tmp}"
mkdir -p "$TMP_BASE/node_modules"
ln -sfn "$PW_SRC" "$TMP_BASE/node_modules/playwright"
echo "Linked $TMP_BASE/node_modules/playwright -> $PW_SRC"
