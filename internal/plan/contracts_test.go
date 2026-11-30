package plan

import (
	"os/exec"
	"strings"
	"testing"
)

// contractDecl is the declaration a repository publishes to say which paths other people consume.
const contractDecl = `{"contracts":[{"paths":["internal/plan/"],"publishes":"plan check refusals"}]}`

// contractPlan is a plan the checker accepts, whose one Findings row cites location: a case varies the
// location and the declaration, never the rest of the record.
func contractPlan(t *testing.T, location string) string {
	t.Helper()
	return header + "| F1 | `" + location + "` drops a quoted comma | data loss | yes | E1 | t.js :: keeps a comma | open | me / 2026-09-10 | - | - |\n" +
		admittedLedger + admittedRow
}

// contractRepo is a repository whose second commit adds touched, so `plan check --base <first commit>`
// reviews exactly that path. The plan lives inside it, as plan check reads it from the worktree.
func contractRepo(t *testing.T, doc, declaration, touched string) (base, planPath string) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "README.md", "repository\n")
	if declaration != "" {
		write(t, dir, contractsName, declaration)
	}
	planPath = write(t, dir, "docs/testing/test-plan.md", doc)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"add", "-A"}, {"commit", "-qm", "base"},
	} {
		git(args...)
	}
	base = git("rev-parse", "HEAD")
	write(t, dir, touched, "package main\n")
	git("add", "-A")
	git("commit", "-qm", "change")
	return base, planPath
}

// A change to a published contract reaches people the plan never names. plan check --base reviews the
// files the change touched, so the refusal has to name the path that triggered it.
func TestCheckRequiresConsumersForADeclaredContractTheChangeTouches(t *testing.T) {
	base, p := contractRepo(t, contractPlan(t, "cmd/tsp/main.go:12"), contractDecl, "internal/plan/contracts.go")
	problems, err := CheckChange(p, base)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"Consumers: missing for the published contract internal/plan/", "plan check refusals", "internal/plan/contracts.go"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("the refusal must name %q: %v", want, problems)
		}
	}
}

// The same change with the search that found no consumer is accepted: the line is a claim the run can
// support, not a formality the checker demands in one spelling only.
func TestCheckAcceptsConsumersNoneWithTheSearchThatFoundNone(t *testing.T) {
	doc := "Consumers: none — searched for callers of the changed refusal and found none outside this package\n\n" +
		contractPlan(t, "cmd/tsp/main.go:12")
	base, p := contractRepo(t, doc, contractDecl, "internal/plan/contracts.go")
	problems, err := CheckChange(p, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Fatalf("a plan that states the search is not refused: %v", problems)
	}
}

// Without a declaration no plan is affected: the rule adds nothing to the problems the document-only
// check already reports.
func TestCheckLeavesAPlanThatTouchesNoContractUntouched(t *testing.T) {
	doc := contractPlan(t, "cmd/tsp/main.go:12")
	base, p := contractRepo(t, doc, contractDecl, "cmd/tsp/main.go")
	problems, err := CheckChange(p, base)
	if err != nil {
		t.Fatal(err)
	}
	document := strings.Join(CheckDocument(doc), "\n")
	if got := strings.Join(problems, "\n"); got != document {
		t.Fatalf("a plan outside every declared contract is unaffected:\n got %q\nwant %q", got, document)
	}
}

// `none` is a placeholder until it says what was searched, and the other spellings of an empty claim are
// the vocabulary the rest of the checker already refuses.
func TestCheckRefusesAConsumersLineThatClaimsNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  string
		want string
	}{
		{"a bare none", "Consumers: none\n\n", "line 1: Consumers: says none without the search that found none"},
		{"an empty line", "Consumers:\n\n", "line 1: Consumers: names no consumer"},
		{"a placeholder", "Consumers: tbd\n\n", "line 1: Consumers: is a placeholder"},
		{"a second line", "Consumers: nobody\n\nConsumers: none — searched and found none\n\n", "line 3: a second Consumers: line duplicates the one on line 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, contractsName, contractDecl)
			// The plan owes a line here: its citation is under the declared contract, so the words of the
			// line it wrote are judged.
			p := write(t, dir, "plan.md", tc.doc+contractPlan(t, "internal/plan/plan.go:5"))
			problems, err := CheckChange(p, "")
			if err != nil {
				t.Fatal(err)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("the refusal must read %q: %v", tc.want, problems)
			}
		})
	}
}

// The line is judged only when the plan owes one: a stray, malformed or duplicated `Consumers:` line in
// a plan whose change reaches no declared contract is not a new refusal.
func TestCheckIgnoresTheConsumersLineWhenNoContractIsTriggered(t *testing.T) {
	for name, line := range map[string]string{
		"a bare none":    "Consumers: none\n\n",
		"an empty line":  "Consumers:\n\n",
		"a second line":  "Consumers: nobody\n\nConsumers: none — searched and found none\n\n",
		"nothing at all": "",
	} {
		t.Run(name, func(t *testing.T) {
			doc := line + contractPlan(t, "cmd/tsp/main.go:12")
			base, p := contractRepo(t, doc, contractDecl, "cmd/tsp/main.go")
			problems, err := CheckChange(p, base)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(problems, "\n"); got != strings.Join(CheckDocument(doc), "\n") {
				t.Fatalf("a plan outside every declared contract stays untouched, got %q", got)
			}
		})
	}
}

// A declaration the checker cannot enforce is named, never read as "no contract": a typo there would turn
// the whole rule off while every plan kept passing.
func TestCheckRefusesADeclarationThatEnforcesNothing(t *testing.T) {
	for name, declaration := range map[string]string{
		"a misspelled top level": `{"contract":[]}`,
		"a path of nothing":      `{"contracts":[{"paths":[""],"publishes":"x"}]}`,
		"a whitespace path":      `{"contracts":[{"paths":["  "],"publishes":"x"}]}`,
		"the repository root":    `{"contracts":[{"paths":["./"],"publishes":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := contractPlan(t, "cmd/tsp/main.go:12")
			base, p := contractRepo(t, doc, declaration, "cmd/tsp/main.go")
			problems, err := CheckChange(p, base)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(problems, "\n")
			if !strings.Contains(joined, contractsName) {
				t.Fatalf("the declaration must be named as unusable, got %q", joined)
			}
		})
	}
}

// A base that cannot be read is a named problem: a contract gate that silently degrades to the plan's own
// citations would pass a contract-changing plan with no Consumers line.
func TestCheckNamesABaseItCannotRead(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, contractsName, contractDecl)
	p := write(t, dir, "plan.md", contractPlan(t, "cmd/tsp/main.go:12"))
	problems, err := CheckChange(p, "origin/main")
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(problems, "\n"); !strings.Contains(joined, "the change could not be read") {
		t.Fatalf("a base outside a worktree must be named, got %q", joined)
	}
}

// Without --base the plan's own citations are the reviewed paths: a Findings row naming a declared
// contract path owes the Consumers line as much as a changed file does.
func TestCheckRequiresConsumersForACitedContractPath(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, contractsName, contractDecl)
	p := write(t, dir, "plan.md", contractPlan(t, "./internal/plan/plan.go:5"))
	problems, err := CheckChange(p, "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"Consumers: missing for the published contract internal/plan/", "internal/plan/plan.go"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("a cited contract path is a reviewed path; the refusal must name %q: %v", want, problems)
		}
	}
}

// A declaration the checker cannot read is a named problem, never a pass: a typo in the file must not
// silently turn the rule off.
func TestCheckNamesAMalformedContractDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name        string
		declaration string
	}{
		{"unreadable JSON", `{"contracts":[`},
		{"a contract with no path", `{"contracts":[{"paths":[],"publishes":"plan check refusals"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, contractsName, tc.declaration)
			p := write(t, dir, "plan.md", contractPlan(t, "src/a.js:5"))
			problems, err := CheckChange(p, "")
			if err != nil {
				t.Fatal(err)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, contractsName) {
				t.Fatalf("a malformed declaration is named: %v", problems)
			}
		})
	}
}

// A declared prefix that can never match a reviewed path turns the rule off, so it is refused: the root, a
// parent segment and an absolute path all normalise to nothing.
func TestCheckRefusesAContractPathThatCannotMatch(t *testing.T) {
	for name, declared := range map[string]string{
		"the repository root": `{"contracts":[{"paths":["."],"publishes":"x"}]}`,
		"a parent segment":    `{"contracts":[{"paths":["../outside"],"publishes":"x"}]}`,
		"an absolute path":    `{"contracts":[{"paths":["/etc/passwd"],"publishes":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := contractPlan(t, "cmd/tsp/main.go:12")
			base, p := contractRepo(t, doc, declared, "cmd/tsp/main.go")
			problems, err := CheckChange(p, base)
			if err != nil {
				t.Fatal(err)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, contractsName) {
				t.Fatalf("a prefix that cannot match must be named, got %q", joined)
			}
		})
	}
}

// A satisfied Consumers: line answers the contract, never a change the checker could not read.
func TestCheckNamesAnUnreadableChangeEvenWithAConsumersLine(t *testing.T) {
	doc := "Consumers: none — searched the repository and the operator docs; nothing outside reads this\n\n" + contractPlan(t, "internal/plan/plan.go:5")
	dir := t.TempDir()
	write(t, dir, contractsName, contractDecl)
	p := write(t, dir, "plan.md", doc)
	problems, err := CheckChange(p, "origin/main")
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(problems, "\n"); !strings.Contains(joined, "the change could not be read") {
		t.Fatalf("an unreadable base must be named even when the line is present, got %q", joined)
	}
}

// A declaration the reader cannot enforce is named: a second JSON value, `null`, an absent contracts list and
// a volume-qualified path all read as "no contract" if they are accepted.
func TestCheckRefusesADeclarationItCannotEnforce(t *testing.T) {
	for name, declared := range map[string]string{
		"trailing content":  `{"contracts":[]} {"contracts":[{"paths":["internal/plan/"]}]}`,
		"a null document":   `null`,
		"no contracts list": `{}`,
		"a volume path":     `{"contracts":[{"paths":["C:/repo/internal/plan"],"publishes":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := contractPlan(t, "cmd/tsp/main.go:12")
			base, p := contractRepo(t, doc, declared, "cmd/tsp/main.go")
			problems, err := CheckChange(p, base)
			if err != nil {
				t.Fatal(err)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, contractsName) {
				t.Fatalf("%q must be named as unusable, got %q", declared, joined)
			}
		})
	}
}

// The normaliser is the one place a declared prefix and a cited path become comparable: a backslash is a
// separator on every host, and a path that can never name something inside the repository is refused.
func TestNormalisePathReadsEveryHostTheSameWay(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"a plain path":             {"internal/plan/", "internal/plan"},
		"a backslash path":         {`internal\plan\`, "internal/plan"},
		"a citation":               {"internal/plan/plan.go:12", "internal/plan/plan.go"},
		"repeated separators":      {"internal//plan//", "internal/plan"},
		"a current-directory path": {"./internal/plan", "internal/plan"},
		"the repository root":      {".", ""},
		"a parent segment":         {"../outside", ""},
		"an absolute path":         {"/etc/passwd", ""},
		"a volume path":            {"C:/repo/internal", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := normalisePath(tc.in); got != tc.want {
				t.Fatalf("normalisePath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
