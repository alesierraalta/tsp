package scripts

import (
	"os/exec"
	"testing"
)

func TestHasLineSurvivesALongList(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}

	// Exceed the 64 KiB pipe buffer so an early-exiting reader triggers SIGPIPE under pipefail.
	const script = `
set -euo pipefail
source ./ci-shard.sh

chunk="TestPaddingLine0123456789abcdefghijklmnopqrstuvwxyz0123456789"
block=""
for _ in $(seq 1 100); do
  block+="${chunk}"$'\n'
done

big="TestTargetFirst"$'\n'
while [ "${#big}" -lt 1200000 ]; do
  big+="$block"
done

fails=0
for _ in $(seq 1 20); do
  if ! has_line "$big" "TestTargetFirst"; then
    fails=$((fails + 1))
  fi
done
if [ "$fails" -ne 0 ]; then
  echo "has_line missed first-line match in ${#big}-byte list ($fails/20 failures)" >&2
  exit 1
fi

if has_line "$big" "TestMissingName"; then
  echo "has_line matched absent name" >&2
  exit 1
fi

if ! has_line $'-flag\nother' "-flag"; then
  echo "has_line failed on leading-dash name" >&2
  exit 1
fi

if has_line "$big" "TestTarget"; then
  echo "has_line matched partial line" >&2
  exit 1
fi
`
	out, err := exec.Command(bash, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("has_line check failed: %v\n%s", err, out)
	}
}
