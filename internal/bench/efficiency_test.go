package bench

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/assets"
	plancheck "github.com/alesierraalta/tsp/internal/plan"
)

func promptArg(t *testing.T, args []string) string {
	t.Helper()
	for i, a := range args {
		if a == "-p" && i+1 < len(args) {
			return args[i+1]
		}
	}
	t.Fatalf("args carry no -p prompt: %v", args)
	return ""
}

func hasArg(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// A bench run receives the skill's full text in its prompt instead of reading SKILL.md from the
// config dir, and the note that overrides the skill's closing instruction: the record comes back in
// the reply, so the run spends neither the skill read nor the plan write.
func TestPiArgsBenchCarriesSkillAndRecordNoteInThePrompt(t *testing.T) {
	key := Key{ID: "c1"}
	opts := Options{ConfigDir: "/cfg", ConfigMode: ConfigBench}
	args := piArgs(key, opts)
	prompt := promptArg(t, args)
	skill, err := fs.ReadFile(assets.Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		string(skill),                     // the embedded skill's own bytes, whatever version is embedded
		agentPrompt(key, opts),            // the run's instruction, unchanged
		"overrides the skill's last line", // the note that replaces the closing line
		"The harness stores them at docs/testing/test-plan.md",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("bench prompt lacks %q", want)
		}
	}
	if !hasArg(args, "--no-skills") {
		t.Fatalf("a bench run must discover no skill on disk once the prompt carries one: %v", args)
	}
}

// Every other mode keeps the run's plain prompt byte for byte: a bare arm, an inherited config, and
// an operator's own custom config are not the arm the efficiency variant measures.
func TestPiArgsOtherModesKeepThePlainPrompt(t *testing.T) {
	key := Key{ID: "c1"}
	for name, opts := range map[string]Options{
		"bare":      {ConfigDir: "/cfg", ConfigMode: ConfigNone},
		"inherited": {},
		"custom":    {ConfigDir: "/cfg", ConfigMode: ConfigCustom},
	} {
		args := piArgs(key, opts)
		if got := promptArg(t, args); got != agentPrompt(key, opts) {
			t.Fatalf("%s prompt = %q, want the plain %q", name, got, agentPrompt(key, opts))
		}
	}
	if hasArg(piArgs(key, Options{ConfigDir: "/cfg", ConfigMode: ConfigCustom}), "--no-skills") {
		t.Fatal("a custom config keeps its own skill setup")
	}
}

// recordTables pulls both record tables out of a final reply: fences around them are stripped
// (the plan reader documents a fenced table instead of scoring it), prose never enters the record,
// and the tables the reply ends with win over an example quoted earlier.
func TestRecordTablesPullBothTablesOutOfTheReply(t *testing.T) {
	reply := strings.Join([]string{
		"Terminé. Aquí está el registro.",
		"",
		"```markdown",
		"## Findings",
		"",
		"| ID | Location | Defect | Data safe | Evidence | Pinning test |",
		"|---|---|---|---|---|---|",
		"| F1 | internal/x.go:12 | off by one | yes | E1 | TestX |",
		"```",
		"",
		"## Evidence ledger",
		"",
		"| ID | Command | Result |",
		"|---|---|---|",
		"| E1 | go test ./... | ok |",
		"",
		"Todo verde.",
	}, "\n")
	findings, ledger, err := recordTables(reply)
	if err != nil {
		t.Fatalf("recordTables: %v", err)
	}
	if !strings.Contains(findings, "| F1 | internal/x.go:12 |") || strings.Contains(findings, "```") {
		t.Fatalf("findings = %q", findings)
	}
	if !strings.Contains(ledger, "| E1 | go test ./... |") || strings.Contains(ledger, "```") {
		t.Fatalf("ledger = %q", ledger)
	}
}

// A reply the skill's closing line would have produced — the short list, no tables — carries no
// record, and only one of the two tables is not a record either.
func TestRecordTablesRefusesAReplyWithoutBothTables(t *testing.T) {
	list := "1. internal/x.go:12 — off by one, pin with TestX (E1)"
	if _, _, err := recordTables(list); err == nil {
		t.Fatal("a short list must not be read as a record")
	}
	onlyFindings := strings.Join([]string{
		"| ID | Location | Defect | Data safe | Evidence | Pinning test |",
		"|---|---|---|---|---|---|",
		"| F1 | internal/x.go:12 | off by one | yes | E1 | TestX |",
	}, "\n")
	if _, _, err := recordTables(onlyFindings); err == nil {
		t.Fatal("a reply without the Evidence ledger is not a record")
	}
}

// storeRecord writes the two tables as the plan the scorer reads: the sections, headings, and rows
// the plan reader already validates, and nothing else.
func TestStoreRecordWritesThePlanFromTheReply(t *testing.T) {
	ws := t.TempDir()
	reply := strings.Join([]string{
		"resumen en prosa",
		"",
		"| ID | Location | Defect | Data safe | Evidence | Pinning test |",
		"|---|---|---|---|---|---|",
		"| F1 | internal/x.go:12 | off by one | yes | E1 | TestX |",
		"",
		"| ID | Command | Result |",
		"|---|---|---|",
		"| E1 | go test ./... | ok |",
	}, "\n")
	if err := storeRecord(ws, reply); err != nil {
		t.Fatalf("storeRecord: %v", err)
	}
	plan, err := os.ReadFile(filepath.Join(ws, PlanPath))
	if err != nil {
		t.Fatalf("the record must land at %s: %v", PlanPath, err)
	}
	if !strings.Contains(string(plan), "## Findings") || !strings.Contains(string(plan), "## Evidence ledger") {
		t.Fatalf("plan = %q", plan)
	}
	header, rows := plancheck.Table(string(plan), "Findings")
	if len(header) == 0 || len(rows) != 1 {
		t.Fatalf("findings table: header=%v rows=%v", header, rows)
	}
	_, ledgerRows := plancheck.Table(string(plan), "Evidence ledger")
	if len(ledgerRows) != 1 {
		t.Fatalf("ledger rows = %v", ledgerRows)
	}
}

// Without both tables there is no record to store: an absent plan stays absent and the plan the
// agent may have written anyway is never touched, so a run that falls back behaves exactly as the
// unmodified runner does.
func TestStoreRecordLeavesTheWorkspaceAloneWithoutTables(t *testing.T) {
	ws := t.TempDir()
	list := "1. internal/x.go:12 — off by one, pin with TestX (E1)"
	if err := storeRecord(ws, list); err == nil {
		t.Fatal("a reply without tables must not be stored")
	}
	if _, err := os.Stat(filepath.Join(ws, PlanPath)); !os.IsNotExist(err) {
		t.Fatalf("the workspace must stay untouched: %v", err)
	}

	sentinel := "the agent's own plan"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(ws, PlanPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, PlanPath), []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := storeRecord(ws, list); err == nil {
		t.Fatal("a reply without tables must not be stored")
	}
	got, err := os.ReadFile(filepath.Join(ws, PlanPath))
	if err != nil || string(got) != sentinel {
		t.Fatalf("existing plan = %q, %v", got, err)
	}
}
