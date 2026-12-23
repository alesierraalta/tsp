package plan

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var suffixedRowID = regexp.MustCompile(`^[EFC][0-9]+-[0-9a-z]{4}$`)

func isSuffixedID(id, prefix string, number int) bool {
	start := prefix + strconv.Itoa(number) + "-"
	if !strings.HasPrefix(id, start) || len(id) != len(start)+4 {
		return false
	}
	for _, r := range id[len(start):] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z')) {
			return false
		}
	}
	return true
}

func ledgerWithIDs(ids ...string) string {
	var b strings.Builder
	b.WriteString(header + admittedLedger)
	for _, id := range ids {
		b.WriteString("| " + id + " | c | cmd | go test ./... | i | o | " + fixtureDigest + " | | host | m | r | observado |\n")
	}
	return b.String()
}

func TestGeneratedIDsAreDistinctAcrossClonesAndMergeCleanly(t *testing.T) {
	// Two checkouts from one base each add a row without --id. The numeric next is the same, but the
	// random suffix must keep the two ids distinct, and the merged document must still pass plan check.
	t.Run("evidence", func(t *testing.T) {
		base, err := os.ReadFile(freshPlan(t))
		if err != nil {
			t.Fatal(err)
		}
		dirA, dirB := t.TempDir(), t.TempDir()
		planA := write(t, dirA, "plan.md", string(base))
		planB := write(t, dirB, "plan.md", string(base))
		lineA, idA, err := AddEvidenceID(planA, observedWithoutID())
		if err != nil {
			t.Fatalf("AddEvidenceID A: %v", err)
		}
		lineB, idB, err := AddEvidenceID(planB, observedWithoutID())
		if err != nil {
			t.Fatalf("AddEvidenceID B: %v", err)
		}
		if !suffixedRowID.MatchString(idA) || !suffixedRowID.MatchString(idB) {
			t.Fatalf("generated ids %q and %q do not have the suffixed form", idA, idB)
		}
		if idA == idB {
			t.Fatalf("two clones from one base got the same id %q", idA)
		}
		rawA, _ := os.ReadFile(planA)
		rawB, _ := os.ReadFile(planB)
		rowB := strings.Split(string(rawB), "\n")[lineB-1]
		merged := strings.Join(insertLine(strings.Split(string(rawA), "\n"), lineA, rowB), "\n")
		if problems := CheckDocument(merged); len(problems) != 0 {
			t.Fatalf("merged evidence plan is not well formed: %v", problems)
		}
		if strings.Count(merged, "| "+idA+" |") != 1 || strings.Count(merged, "| "+idB+" |") != 1 {
			t.Fatalf("merged plan lost or duplicated one of %s / %s:\n%s", idA, idB, merged)
		}
	})

	t.Run("finding", func(t *testing.T) {
		base := addPlan()
		dirA, dirB := t.TempDir(), t.TempDir()
		planA := write(t, dirA, "plan.md", base)
		planB := write(t, dirB, "plan.md", base)
		f := openFinding()
		f.ID = ""
		lineA, idA, err := AddFindingID(planA, f)
		if err != nil {
			t.Fatalf("AddFindingID A: %v", err)
		}
		lineB, idB, err := AddFindingID(planB, f)
		if err != nil {
			t.Fatalf("AddFindingID B: %v", err)
		}
		if !suffixedRowID.MatchString(idA) || !suffixedRowID.MatchString(idB) {
			t.Fatalf("generated ids %q and %q do not have the suffixed form", idA, idB)
		}
		if idA == idB {
			t.Fatalf("two clones from one base got the same id %q", idA)
		}
		rawA, _ := os.ReadFile(planA)
		rawB, _ := os.ReadFile(planB)
		rowB := strings.Split(string(rawB), "\n")[lineB-1]
		merged := strings.Join(insertLine(strings.Split(string(rawA), "\n"), lineA, rowB), "\n")
		if problems := CheckDocument(merged); len(problems) != 0 {
			t.Fatalf("merged finding plan is not well formed: %v", problems)
		}
		if strings.Count(merged, "| "+idA+" |") != 1 || strings.Count(merged, "| "+idB+" |") != 1 {
			t.Fatalf("merged plan lost or duplicated one of %s / %s:\n%s", idA, idB, merged)
		}
	})
}

func observedWithoutID() Evidence {
	e := observed()
	e.ID = ""
	return e
}

// A suffixed id still carries its leading number, so the next row keeps growing instead of falling back
// to E1/F1; old bare ids remain valid rows the same way.
func TestGeneratedIDsContinueAfterSuffixedAndOldRows(t *testing.T) {
	p := freshPlan(t)
	e := observed()
	e.ID = "E7-abcd"
	if _, err := AddEvidence(p, e); err != nil {
		t.Fatalf("seed suffixed evidence row: %v", err)
	}
	_, gotE, err := AddEvidenceID(p, observedWithoutID())
	if err != nil {
		t.Fatalf("AddEvidenceID after E7-abcd: %v", err)
	}
	if !regexp.MustCompile(`^E8-[0-9a-z]{4}$`).MatchString(gotE) {
		t.Fatalf("next evidence id = %q, want E8-<suffix>", gotE)
	}

	pOld := freshPlan(t)
	oldE := observed()
	oldE.ID = "E1"
	if _, err := AddEvidence(pOld, oldE); err != nil {
		t.Fatalf("old E1 row must stay valid: %v", err)
	}
	_, gotOldE, err := AddEvidenceID(pOld, observedWithoutID())
	if err != nil {
		t.Fatalf("AddEvidenceID after E1: %v", err)
	}
	if !regexp.MustCompile(`^E2-[0-9a-z]{4}$`).MatchString(gotOldE) {
		t.Fatalf("next evidence id after E1 = %q, want E2-<suffix>", gotOldE)
	}

	pf := write(t, t.TempDir(), "plan.md", addPlan())
	f := openFinding()
	f.ID = "F12-a0zq"
	if _, err := AddFinding(pf, f); err != nil {
		t.Fatalf("seed suffixed finding row: %v", err)
	}
	f.ID = ""
	_, gotF, err := AddFindingID(pf, f)
	if err != nil {
		t.Fatalf("AddFindingID after F12-a0zq: %v", err)
	}
	if !regexp.MustCompile(`^F13-[0-9a-z]{4}$`).MatchString(gotF) {
		t.Fatalf("next finding id = %q, want F13-<suffix>", gotF)
	}

	pfOld := write(t, t.TempDir(), "plan.md", addPlan())
	oldF := openFinding()
	if _, err := AddFinding(pfOld, oldF); err != nil {
		t.Fatalf("old F1 row must stay valid: %v", err)
	}
	oldF.ID = ""
	_, gotOldF, err := AddFindingID(pfOld, oldF)
	if err != nil {
		t.Fatalf("AddFindingID after F1: %v", err)
	}
	if !regexp.MustCompile(`^F2-[0-9a-z]{4}$`).MatchString(gotOldF) {
		t.Fatalf("next finding id after F1 = %q, want F2-<suffix>", gotOldF)
	}
}

func TestAddFindingShortEvidenceReference(t *testing.T) {
	t.Run("unique suffixed row resolves and full id is written", func(t *testing.T) {
		p := write(t, t.TempDir(), "plan.md", ledgerWithIDs("E1-k3f9"))
		f := openFinding()
		f.Evidence = "E1"
		line, err := AddFinding(p, f)
		if err != nil {
			t.Fatalf("AddFinding with short evidence: %v", err)
		}
		raw, _ := os.ReadFile(p)
		cells := split(strings.Split(string(raw), "\n")[line-1])
		if cells[4] != "E1-k3f9" {
			t.Fatalf("evidence cell = %q, want full id E1-k3f9", cells[4])
		}
		if problems := CheckDocument(string(raw)); len(problems) != 0 {
			t.Fatalf("written plan is not well formed: %v", problems)
		}
	})

	t.Run("ambiguous short reference names candidates and leaves file unchanged", func(t *testing.T) {
		p := write(t, t.TempDir(), "plan.md", ledgerWithIDs("E1-aaaa", "E1-bbbb"))
		before, _ := os.ReadFile(p)
		f := openFinding()
		f.Evidence = "E1"
		_, err := AddFinding(p, f)
		if err == nil || !strings.Contains(err.Error(), "E1-aaaa") || !strings.Contains(err.Error(), "E1-bbbb") {
			t.Fatalf("ambiguous short evidence = %v, want error naming both candidates", err)
		}
		after, _ := os.ReadFile(p)
		if string(after) != string(before) {
			t.Fatal("ambiguous short evidence moved the plan")
		}
	})

	t.Run("exact match wins over a suffixed row", func(t *testing.T) {
		p := write(t, t.TempDir(), "plan.md", ledgerWithIDs("E1", "E1-aaaa"))
		f := openFinding()
		f.Evidence = "E1"
		line, err := AddFinding(p, f)
		if err != nil {
			t.Fatalf("AddFinding exact evidence: %v", err)
		}
		raw, _ := os.ReadFile(p)
		cells := split(strings.Split(string(raw), "\n")[line-1])
		if cells[4] != "E1" {
			t.Fatalf("evidence cell = %q, want exact id E1", cells[4])
		}
	})
}

func TestSettleShortFindingReference(t *testing.T) {
	t.Run("unique suffixed row resolves", func(t *testing.T) {
		p := write(t, t.TempDir(), "plan.md", addPlan())
		f := openFinding()
		f.ID = "F3-k2lm"
		f.Test = "src/a.test.js :: a"
		if _, err := AddFinding(p, f); err != nil {
			t.Fatal(err)
		}
		line, err := Settle(p, SettleEdit{ID: "F3", Status: "fixed"})
		if err != nil {
			t.Fatalf("Settle short id: %v", err)
		}
		raw, _ := os.ReadFile(p)
		row := strings.Split(string(raw), "\n")[line-1]
		if !strings.Contains(row, "| F3-k2lm |") || !strings.Contains(row, "| fixed |") {
			t.Fatalf("settled row = %q, want F3-k2lm fixed", row)
		}
	})

	t.Run("ambiguous short reference names candidates and leaves file unchanged", func(t *testing.T) {
		p := write(t, t.TempDir(), "plan.md", addPlan())
		for _, id := range []string{"F3-aaaa", "F3-bbbb"} {
			f := openFinding()
			f.ID = id
			if _, err := AddFinding(p, f); err != nil {
				t.Fatal(err)
			}
		}
		before, _ := os.ReadFile(p)
		_, err := Settle(p, SettleEdit{ID: "F3", Status: "fixed"})
		if err == nil || !strings.Contains(err.Error(), "F3-aaaa") || !strings.Contains(err.Error(), "F3-bbbb") {
			t.Fatalf("ambiguous settle = %v, want error naming both candidates", err)
		}
		after, _ := os.ReadFile(p)
		if string(after) != string(before) {
			t.Fatal("ambiguous settle moved the plan")
		}
	})

	t.Run("exact match wins over a suffixed row", func(t *testing.T) {
		p := write(t, t.TempDir(), "plan.md", addPlan())
		for _, id := range []string{"F3", "F3-aaaa"} {
			f := openFinding()
			f.ID = id
			f.Test = "src/a.test.js :: a"
			if _, err := AddFinding(p, f); err != nil {
				t.Fatal(err)
			}
		}
		line, err := Settle(p, SettleEdit{ID: "F3", Status: "fixed"})
		if err != nil {
			t.Fatalf("Settle exact id: %v", err)
		}
		raw, _ := os.ReadFile(p)
		rows := strings.Split(string(raw), "\n")
		if !strings.Contains(rows[line-1], "| F3 |") || !strings.Contains(rows[line-1], "| fixed |") {
			t.Fatalf("settled row = %q, want exact F3 fixed", rows[line-1])
		}
		if !strings.Contains(string(raw), "| F3-aaaa |") || strings.Count(string(raw), "| fixed |") != 1 {
			t.Fatalf("settling F3 must leave F3-aaaa untouched:\n%s", raw)
		}
	})
}

func TestRecordDigestResolvesShortEvidenceReference(t *testing.T) {
	p := freshPlan(t)
	_, id, err := AddEvidenceID(p, observedWithoutID())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	updated, err := RecordDigest(string(raw), "E1", fixtureDigest)
	if err != nil {
		t.Fatalf("RecordDigest short id: %v", err)
	}
	if !strings.Contains(updated, fixtureDigest) || !strings.Contains(updated, id) {
		t.Fatalf("recorded digest did not land on %s:\n%s", id, updated)
	}
}

func TestSecurityCoverageGeneratedIDsAndShortEvidence(t *testing.T) {
	t.Run("generated ids have suffixes and numbering continues", func(t *testing.T) {
		p := freshPlan(t)
		ev := observedWithoutID()
		rows := []SecurityCoverage{
			{Source: "garak.report.jsonl:3", Kind: "attack class", Subject: "web_injection.MarkdownImageExfil", Disposition: "blocked", Reason: "r"},
			{Source: "garak.report.jsonl:5", Kind: "attack class", Subject: "encoding.InjectBase64", Disposition: "blocked", Reason: "r"},
		}
		res, err := AppendSecurityCoverage(p, &ev, rows)
		if err != nil {
			t.Fatalf("AppendSecurityCoverage: %v", err)
		}
		if !regexp.MustCompile(`^E1-[0-9a-z]{4}$`).MatchString(res.EvidenceID) {
			t.Fatalf("evidence id = %q, want E1-<suffix>", res.EvidenceID)
		}
		if len(res.CoverageIDs) != 2 || !regexp.MustCompile(`^C1-[0-9a-z]{4}$`).MatchString(res.CoverageIDs[0]) || !regexp.MustCompile(`^C2-[0-9a-z]{4}$`).MatchString(res.CoverageIDs[1]) {
			t.Fatalf("coverage ids = %v, want C1-<suffix>, C2-<suffix>", res.CoverageIDs)
		}
		nextE, nextC, err := NextIDs(p)
		if err != nil || nextE != 2 || nextC != 3 {
			t.Fatalf("NextIDs = (%d, %d, %v), want (2, 3, nil)", nextE, nextC, err)
		}
	})

	t.Run("numbering continues after a suffixed coverage row", func(t *testing.T) {
		p := freshPlan(t)
		first := []SecurityCoverage{{ID: "C7-abcd", Source: "a.go:1", Kind: "surface", Subject: "s", Disposition: "blocked", Reason: "r"}}
		if _, err := AppendSecurityCoverage(p, nil, first); err != nil {
			t.Fatalf("seed C7-abcd: %v", err)
		}
		res, err := AppendSecurityCoverage(p, nil, []SecurityCoverage{{Source: "a.go:1", Kind: "surface", Subject: "s", Disposition: "blocked", Reason: "r"}})
		if err != nil {
			t.Fatalf("AppendSecurityCoverage after C7-abcd: %v", err)
		}
		if len(res.CoverageIDs) != 1 || !regexp.MustCompile(`^C8-[0-9a-z]{4}$`).MatchString(res.CoverageIDs[0]) {
			t.Fatalf("next coverage id = %v, want C8-<suffix>", res.CoverageIDs)
		}
	})

	t.Run("short evidence reference resolves to full id", func(t *testing.T) {
		p := freshPlan(t)
		e := observed()
		e.ID = "E1-k3f9"
		if _, err := AddEvidence(p, e); err != nil {
			t.Fatal(err)
		}
		res, err := AppendSecurityCoverage(p, nil, []SecurityCoverage{{
			Source: "a.go:1", Kind: "surface", Subject: "s", Disposition: "blocked", Reason: "r", EvidenceID: "E1",
		}})
		if err != nil {
			t.Fatalf("AppendSecurityCoverage short evidence: %v", err)
		}
		raw, _ := os.ReadFile(p)
		if !strings.Contains(string(raw), "| E1-k3f9 |") {
			t.Fatalf("coverage row did not write full evidence id:\n%s", raw)
		}
		if len(res.CoverageIDs) != 1 {
			t.Fatalf("coverage ids = %v", res.CoverageIDs)
		}
	})

	t.Run("ambiguous short evidence refuses without writing", func(t *testing.T) {
		p := freshPlan(t)
		for _, id := range []string{"E1-aaaa", "E1-bbbb"} {
			e := observed()
			e.ID = id
			if _, err := AddEvidence(p, e); err != nil {
				t.Fatal(err)
			}
		}
		before, _ := os.ReadFile(p)
		_, err := AppendSecurityCoverage(p, nil, []SecurityCoverage{{
			Source: "a.go:1", Kind: "surface", Subject: "s", Disposition: "blocked", Reason: "r", EvidenceID: "E1",
		}})
		if err == nil || !strings.Contains(err.Error(), "E1-aaaa") || !strings.Contains(err.Error(), "E1-bbbb") {
			t.Fatalf("ambiguous coverage evidence = %v, want error naming both candidates", err)
		}
		after, _ := os.ReadFile(p)
		if string(after) != string(before) {
			t.Fatal("refused coverage append moved the plan")
		}
	})
}
