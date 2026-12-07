#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
SRC="$REPO_ROOT/assets/skills/test-strategy"
OUT="${1:-$HOME/.cache/tsp-590/arm-b}"
DEST="$OUT/skills/test-strategy"

rm -rf "$OUT"
mkdir -p "$OUT/skills"
cp -a "$SRC" "$DEST"

rm -f \
  "$DEST/references/screen-flows.md" \
  "$DEST/assets/screen-flow-run.mjs" \
  "$DEST/assets/save-button.json"

python3 -c '
import pathlib, sys
p = pathlib.Path(sys.argv[1])
lines = p.read_text().splitlines(keepends=True)
target = "- Screens, routes, or UI components a user sees (optional): `references/screen-flows.md`\n"
filtered = [l for l in lines if l != target]
assert len(filtered) == len(lines) - 1, f"expected 1 line removed, got {len(lines) - len(filtered)}"
p.write_text("".join(filtered))
' "$DEST/SKILL.md"

echo "Built arm B at: $OUT"
diff -ru "$SRC" "$DEST" || true
