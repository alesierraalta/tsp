package evidence

import (
	"testing"

	"github.com/alesierraalta/tsp/internal/plan"
)

// A row with two defects is refused for the one asked about first, before any command runs.
func TestAdmitReportsTheFirstDefectOfARow(t *testing.T) {
	pin := "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	cases := []struct {
		name   string
		edit   func(*plan.LedgerRow)
		reason string
	}{
		{"shape before label", func(r *plan.LedgerRow) { r.Cells, r.HeaderCells, r.Label = 3, 4, "razonado" }, ReasonMalformedRow},
		{"label before command", func(r *plan.LedgerRow) { r.Label, r.Admit = "razonado", "" }, ReasonLabelNotObservado},
		{"command before normalize", func(r *plan.LedgerRow) { r.Admit, r.Normalize = "", "([" }, ReasonNoAdmitCommand},
		{"normalize before expect", func(r *plan.LedgerRow) { r.Normalize, r.Expect = "([", "maybe" }, ReasonNormalizeInvalid},
		{"expect before mode", func(r *plan.LedgerRow) { r.Expect, r.Mode = "maybe", ModeSandbox }, ReasonExpectInvalid},
		{"mode before mutation", func(r *plan.LedgerRow) { r.Mode, r.Mutate = ModeSandbox, "nonsense" }, ReasonModeMismatch},
		{"mutation before dry run", func(r *plan.LedgerRow) { r.Mutate = "nonsense" }, plan.ReasonMutationMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := row("E1", "go test ./...", pin, "observado")
			c.edit(&r)
			got := Admit([]plan.LedgerRow{r}, Options{Mode: ModeHost}, Deps{})[0]
			if got.Verdict != VerdictRefused || got.Reason != c.reason || got.Command != "" {
				t.Fatalf("got verdict %q, reason %q, command %q", got.Verdict, got.Reason, got.Command)
			}
		})
	}
}

// A refused pin still says what was run and what it printed.
func TestAdmitKeepsTheObservationOnAPinRefusal(t *testing.T) {
	for _, pin := range []string{"", "sha256:stale"} {
		got, _ := admit(t, []plan.LedgerRow{row("E1", "go test ./...", pin, "observado")}, Options{Execute: true}, "one\ntwo\n", nil)
		want := digest(t, "one\ntwo\n", "")
		if got[0].Verdict != VerdictRefused || got[0].Command != "go test ./..." || got[0].Digest != want || got[0].Lines != 2 {
			t.Fatalf("pin %q: got %+v", pin, got[0])
		}
	}
}
