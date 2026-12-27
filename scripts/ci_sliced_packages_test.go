package scripts

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A sliced package runs in no shard, so without a job of its own in ci.yml its tests would stop running and every
// check would stay green.
func TestEverySlicedPackageHasItsOwnJob(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	out, err := exec.Command(bash, "-c", `source ./ci-shard.sh; printf '%s\n' "${SLICED[@]}"; echo --; printf '%s\n' "${SLICED[@]}" example.com/other | unsliced`).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	list, left, _ := strings.Cut(string(out), "--\n")
	sliced := strings.Fields(list)
	if len(sliced) < 3 || strings.TrimSpace(left) != "example.com/other" {
		t.Fatalf("sliced %q, left for the shards %q", sliced, left)
	}
	workflow, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range sliced {
		dir := "./" + strings.TrimPrefix(pkg, "github.com/alesierraalta/tsp/")
		if !strings.Contains(string(workflow), "go test "+dir+" ") {
			t.Errorf("%s is sliced and no job of ci.yml runs `go test %s`", pkg, dir)
		}
	}
}
