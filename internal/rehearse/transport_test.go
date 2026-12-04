package rehearse

import (
	"strings"
	"testing"
)

// A fetch keeps the operator's SSH command and credential helper; every other git call still runs without them.
func TestFetchKeepsTheOperatorsTransport(t *testing.T) {
	overrides := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.sshCommand=false", "-c", "credential.helper=", "-c", "diff.x.textconv=false"}
	got := strings.Join(withoutTransportOverrides(overrides), " ")
	if strings.Contains(got, "sshCommand") || strings.Contains(got, "credential.helper") {
		t.Fatalf("fetch overrides still disable the transport: %s", got)
	}
	for _, keep := range []string{"core.hooksPath=/dev/null", "core.fsmonitor=false", "diff.x.textconv=false"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("fetch overrides lost %s: %s", keep, got)
		}
	}
}
