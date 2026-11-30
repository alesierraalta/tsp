package plan

import (
	"strings"
	"testing"
)

// The two sections a plan that declares a trigger owes, written the way a plan answers them.
const (
	riskRevert = "## Revert\n\nRevert the squash commit on `main`; the change writes no stored state.\n"
	riskSignal = "## Signal\n\n`tsp check` starts failing on the released binary within one run.\n"
)

// riskDoc is a valid plan with one `Risk:` declaration and the sections the case keeps.
func riskDoc(line string, sections ...string) string {
	return line + "\n\n" + addPlan() + "\n" + strings.Join(sections, "\n")
}

// A declared trigger is a promise the plan makes to its reviewer: how the change is undone and what tells us it
// went wrong. Each of the five triggers owes both sections, and a plan missing either is refused naming the
// trigger it declared.
func TestRiskTriggersOweRevertAndSignal(t *testing.T) {
	for _, trigger := range []string{"data", "security", "contract", "concurrency", "delivery"} {
		for _, tc := range []struct {
			name     string
			sections []string
			want     string
		}{
			{"Revert missing", []string{riskSignal}, "the plan owes a Revert section that says how this change is undone"},
			{"Signal missing", []string{riskRevert}, "the plan owes a Signal section that says what tells us this change went wrong"},
			{"both present", []string{riskRevert, riskSignal}, ""},
		} {
			t.Run(trigger+"/"+tc.name, func(t *testing.T) {
				problems := riskProblems(riskDoc("Risk: "+trigger, tc.sections...), t.TempDir(), "")
				if tc.want == "" {
					if len(problems) != 0 {
						t.Fatalf("a plan that owes both sections was refused: %v", problems)
					}
					return
				}
				if len(problems) != 1 || !strings.Contains(problems[0], "Risk: "+trigger+": "+tc.want) {
					t.Fatalf("want one problem naming %q, got %v", tc.want, problems)
				}
			})
		}
	}
}

// The vocabulary is closed and each trigger is declared once: a plan that invents a word or repeats one is
// refused against the line it wrote, so the reader opens the declaration the message quotes.
func TestRiskLineRefusesAWordOutsideTheVocabularyAndARepeatedTrigger(t *testing.T) {
	for _, tc := range []struct {
		name, line, want string
	}{
		{"invented trigger", "Risk: migration", `line 1: Risk: "migration" is not a trigger`},
		{"repeated trigger", "Risk: data, data", "line 1: Risk: declares the trigger data twice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems := riskProblems(riskDoc(tc.line, riskRevert, riskSignal), t.TempDir(), "")
			if len(problems) != 1 || !strings.Contains(problems[0], tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}

// A section that exists but says nothing is the obligation dodged, so a blank one, one holding only the plan's
// placeholder, and one holding only template guidance are refused like a missing section.
func TestRiskRefusesASectionThatSaysNothing(t *testing.T) {
	for _, tc := range []struct {
		name, revert, signal, want string
	}{
		{"blank Revert", "## Revert\n\n   \n", riskSignal, "the Revert section is empty or carries only placeholders"},
		{"placeholder Revert", "## Revert\n\n-\n", riskSignal, "the Revert section is empty or carries only placeholders"},
		{"guidance-only Signal", riskRevert, "## Signal\n\n<!-- what tells us it went wrong -->\n\nTBD\n", "the Signal section is empty or carries only placeholders"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems := riskProblems(riskDoc("Risk: data", tc.revert, tc.signal), t.TempDir(), "")
			if len(problems) != 1 || !strings.Contains(problems[0], "Risk: data: "+tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}

// The rule adds nothing to a plan that declares no trigger and reaches no declared contract: inside a repository
// that declares one, the plan is byte-identically what the document-only check says.
func TestRiskLeavesAPlanWithoutATriggerUntouched(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".tsp-contracts.json", `{"contracts":[{"paths":["internal/plan/"],"publishes":"plan check refusals"}]}`)
	doc := addPlan()
	want := CheckDocument(doc)
	if len(want) != 0 {
		t.Fatalf("the fixture is not a valid plan: %v", want)
	}
	got, err := CheckAgainst(write(t, dir, "plan.md", doc), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("a low-risk plan changed: want %v, got %v", want, got)
	}
}

// A declaration the checker cannot enforce is named instead of read as empty: a typo there must not silently
// switch the mechanical half of the rule off.
func TestRiskNamesADeclarationItCannotEnforce(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"malformed", `{"contracts":[`, ".tsp-contracts.json is not a valid declaration"},
		{"contract with no path", `{"contracts":[{"publishes":"the calc API"}]}`, "declares a contract with no path"},
		{"path that names nothing", `{"contracts":[{"paths":["./"],"publishes":"the calc API"}]}`, `declares a contract path "./" that names nothing`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, ".tsp-contracts.json", tc.body)
			problems := riskProblems(addPlan(), dir, "")
			if len(problems) != 1 || !strings.Contains(problems[0], tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}

// The template ships its guidance as an HTML comment: a section that carries nothing else answered nothing.
func TestRiskRefusesASectionThatIsOnlyATemplateComment(t *testing.T) {
	for name, body := range map[string]string{
		"a one-line comment":    "<!-- say how it is undone -->\n",
		"a multi-line comment":  "<!--\nsay how it is undone\nand what tells us\n-->\n",
		"a comment then a dash": "<!--\nguidance\n-->\n-\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc := riskDoc("Risk: data", "## Revert\n\n"+body, riskSignal)
			problems := riskProblems(doc, t.TempDir(), "")
			if len(problems) != 1 || !strings.Contains(problems[0], "Revert section") {
				t.Fatalf("a comment is not an answer, got %v", problems)
			}
		})
	}
}

// A declaration the reader cannot enforce is named: trailing content, a null document and a path that names no
// directory all turn the mechanical trigger off, so each one is refused rather than read as "no contract".
func TestRiskRefusesADeclarationItCannotEnforce(t *testing.T) {
	for name, body := range map[string]string{
		"trailing content":    `{"contracts":[{"paths":["internal/plan/"]}]} {"contracts":[]}`,
		"a null document":     `null`,
		"the repository root": `{"contracts":[{"paths":["."]}]}`,
		"a parent segment":    `{"contracts":[{"paths":["../outside/"]}]}`,
		"an absolute path":    `{"contracts":[{"paths":["/etc/"]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, riskContractsName, body)
			if problems := riskProblems(riskDoc(""), dir, ""); !strings.Contains(strings.Join(problems, "\n"), riskContractsName) {
				t.Fatalf("%q must be named as unusable, got %v", body, problems)
			}
		})
	}
}

// A `#` line that is not a Markdown heading is content: it names a real answer, so it keeps the section
// from reading as empty.
func TestRiskReadsAHashLineThatIsNotAHeadingAsContent(t *testing.T) {
	for name, body := range map[string]string{
		"an issue reference": "#412 is reverted with the squash commit\n",
		"a glued hash word":  "#412-revert was rehearsed in staging and passes\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc := riskDoc("Risk: data", "## Revert\n\n"+body, riskSignal)
			if problems := riskProblems(doc, t.TempDir(), ""); len(problems) != 0 {
				t.Fatalf("a hash line that is not a heading answers the section, got %v", problems)
			}
		})
	}
}

// The declaration belongs to the plan header: a body sentence, a commented example and a fenced example are
// prose, so a plan that never declared a trigger is not refused for one.
func TestRiskIgnoresADeclarationThatIsNotInTheHeader(t *testing.T) {
	body := riskDoc("") + "## Notes\n\nRisk: banana in a body sentence is prose, not a declaration.\n"
	if problems := riskProblems(body, t.TempDir(), ""); len(problems) != 0 {
		t.Fatalf("a body sentence declares nothing, got %v", problems)
	}
	commented := "<!--\nRisk: data\n-->\n\n" + riskDoc("")
	if problems := riskProblems(commented, t.TempDir(), ""); len(problems) != 0 {
		t.Fatalf("a commented declaration declares nothing, got %v", problems)
	}
	fenced := "```\nRisk: data\n```\n\n" + riskDoc("")
	if problems := riskProblems(fenced, t.TempDir(), ""); len(problems) != 0 {
		t.Fatalf("a fenced example declares nothing, got %v", problems)
	}
}

// An empty fenced block answers nothing: the fence and its language token are structure.
func TestRiskRefusesASectionWhoseOnlyBodyIsAnEmptyFence(t *testing.T) {
	for name, body := range map[string]string{
		"a bare fence":            "```\n```\n",
		"a fence with a language": "```sh\n```\n",
		"a tilde fence":           "~~~\n~~~\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc := riskDoc("Risk: data", "## Revert\n\n"+body, riskSignal)
			if problems := riskProblems(doc, t.TempDir(), ""); len(problems) != 1 || !strings.Contains(problems[0], "Revert section") {
				t.Fatalf("an empty fence answers nothing, got %v", problems)
			}
		})
	}
}

// A contracts key that does not hold a list is a declaration the reader cannot enforce, so it is named.
func TestRiskRefusesAContractsKeyThatIsNotAList(t *testing.T) {
	for name, body := range map[string]string{
		"a null contracts key": `{"contracts":null}`,
		"a string contracts":   `{"contracts":"internal/plan"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, riskContractsName, body)
			if problems := riskProblems(riskDoc(""), dir, ""); !strings.Contains(strings.Join(problems, "\n"), riskContractsName) {
				t.Fatalf("%q must be named as unusable, got %v", body, problems)
			}
		})
	}
}
