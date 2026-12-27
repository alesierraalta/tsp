package plan

import "testing"

func TestGapsListsOwnersWithoutTheQuotesOfTheCell(t *testing.T) {
	for cell, want := range map[string]string{
		`"appsec-auditor", "reliability-testing"`: "Security (appsec-auditor, reliability-testing)",
		`“appsec-auditor” and „reliability“`:      "Security (appsec-auditor and reliability)",
		`«appsec-auditor»`:                        "Security (appsec-auditor)",
		`'appsec-auditor','reliability'`:          "Security (appsec-auditor,reliability)",
		`‘appsec-auditor’ (the team's)`:           "Security (appsec-auditor (the team's))",
		`""`:                                      "Security",
	} {
		doc := "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
			"| Security | " + cell + " | untrusted input | pending |\n\n" + sprintf(ranked, "done", "done")
		g, err := GapsIn(doc)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.UnsweptLayers) != 1 || g.UnsweptLayers[0] != "(line 5): "+want {
			t.Errorf("cell %s: unswept = %q, want %q", cell, g.UnsweptLayers, "(line 5): "+want)
		}
	}
}
