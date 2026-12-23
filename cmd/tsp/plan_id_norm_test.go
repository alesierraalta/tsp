package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func planWithBacktickedIDs(t *testing.T, ledgerID, findingID, evidenceID string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plan.md")
	doc := "## Findings\n\n" +
		"| Id | Finding | Severity | Data safe? | Evidence id | Pinning test | Status | Verdict by / date | Reason | Fingerprint |\n" +
		"|---|---|---|---|---|---|---|---|---|---|\n" +
		"| " + findingID + " | `src/a.js:1` defect | low | yes | " + evidenceID + " | - | open | me | why | - |\n" +
		"\n## Evidence ledger\n\n" + ledgerHeader + ledgerRow(ledgerID, "`printf 'observed\\n'`")
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlanAdmitBacktickedLedgerIDs(t *testing.T) {
	bin := buildCLI(t)
	spellings := []struct{ name, id string }{
		{"plain", "E1"},
		{"backticked", "`E1`"},
	}
	for _, ledger := range spellings {
		for _, arg := range spellings {
			t.Run("only/"+ledger.name+" ledger/"+arg.name+" arg", func(t *testing.T) {
				path := planWithBacktickedIDs(t, ledger.id, "F1", "E1")
				out, code := runCLI(t, bin, "plan", "admit", "--path", path, "--only", arg.id)
				if code != 0 || !strings.Contains(out, "WOULD RUN") || !strings.Contains(out, "E1") {
					t.Fatalf("--only %q with ledger id %q = %d\n%s", arg.id, ledger.id, code, out)
				}
			})
			t.Run("record/"+ledger.name+" ledger/"+arg.name+" arg", func(t *testing.T) {
				path := planWithBacktickedIDs(t, ledger.id, "F1", "E1")
				out, code := runCLI(t, bin, "plan", "admit", "--path", path, "--execute", "--record", arg.id)
				if code != 0 || !strings.Contains(out, "RECORDED") || !strings.Contains(out, "E1") {
					t.Fatalf("--record %q with ledger id %q = %d\n%s", arg.id, ledger.id, code, out)
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !digestRe.MatchString(string(raw)) || !strings.Contains(string(raw), "| "+ledger.id+" |") {
					t.Fatalf("record did not pin the digest on row %q:\n%s", ledger.id, raw)
				}
			})
		}
	}
}

func TestPlanAdmitUnknownIDWithBacktickedLedger(t *testing.T) {
	bin := buildCLI(t)
	for _, flag := range []string{"--only", "--record"} {
		for _, arg := range []string{"ZZZ", "`ZZZ`"} {
			t.Run(flag+"/"+arg, func(t *testing.T) {
				path := planWithBacktickedIDs(t, "`E1`", "F1", "E1")
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				args := []string{"plan", "admit", "--path", path, flag, arg}
				if flag == "--record" {
					args = append(args, "--execute")
				}
				out, code := runCLI(t, bin, args...)
				if code != 2 || !strings.Contains(out, "ZZZ") || !strings.Contains(out, flag) || !strings.Contains(out, "E1") {
					t.Fatalf("unknown %s %q = %d\n%s", flag, arg, code, out)
				}
				after, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(after) != string(before) {
					t.Fatal("a refused id changed the plan")
				}
			})
		}
	}
}

func TestPlanEvidenceAndSettleIDsWithBacktickedLedger(t *testing.T) {
	bin := buildCLI(t)
	t.Run("add-finding evidence", func(t *testing.T) {
		for _, arg := range []string{"E1", "`E1`"} {
			t.Run(arg, func(t *testing.T) {
				path := planWithBacktickedIDs(t, "`E1`", "F1", "E1")
				out, code := runCLI(t, bin, "plan", "add-finding", "--path", path,
					"--id", "F2", "--location", "src/a.js:2", "--severity", "low", "--data-safe", "yes",
					"--evidence", arg, "--status", "open", "--verdict-by", "me", "--reason", "why")
				if code != 0 || !strings.Contains(out, "F2") {
					t.Fatalf("add-finding --evidence %q = %d\n%s", arg, code, out)
				}
				if out, code := runCLI(t, bin, "plan", "check", "--path", path); code != 0 {
					t.Fatalf("plan check after add-finding = %d\n%s", code, out)
				}
			})
		}
	})
	t.Run("settle finding", func(t *testing.T) {
		for _, finding := range []string{"F1", "`F1`"} {
			for _, arg := range []string{"F1", "`F1`"} {
				t.Run(finding+"/"+arg, func(t *testing.T) {
					path := planWithBacktickedIDs(t, "`E1`", finding, "E1")
					out, code := runCLI(t, bin, "plan", "settle", "--path", path, "--id", arg, "--status", "wontfix", "--reason", "stays")
					if code != 0 || !strings.Contains(out, "settled") {
						t.Fatalf("settle --id %q on row %q = %d\n%s", arg, finding, code, out)
					}
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(string(raw), "| wontfix |") || !strings.Contains(string(raw), "| "+finding+" |") {
						t.Fatalf("settle did not rewrite row %q:\n%s", finding, raw)
					}
					if out, code := runCLI(t, bin, "plan", "check", "--path", path); code != 0 {
						t.Fatalf("plan check after settle = %d\n%s", code, out)
					}
				})
			}
		}
	})
}
