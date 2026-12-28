package bench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// corpusDir is the shipped benchmark; tests here check the corpus itself, not the runner.
func corpusDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "bench", "cases")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("no shipped corpus beside the module")
	}
	return dir
}

// vendoredCases are the shipped cases that carry their own fixture/ and fix/. A case shipped by reference
// (SOURCE.json) is built from its upstream on demand, so the offline checks below cannot read it; its own
// completeness is checked by TestCorpusSourceCasesAreComplete.
func vendoredCases(t *testing.T) []string {
	t.Helper()
	all, _ := filepath.Glob(filepath.Join(corpusDir(t), "*"))
	var cases []string
	for _, c := range all {
		if _, err := os.Stat(filepath.Join(c, SourceFile)); err != nil {
			cases = append(cases, c)
		}
	}
	return cases
}

// A case shipped by reference names a fetchable repository, a full commit and a patch that exists, and its
// key defects sit in files that patch changes: without that, no build could put the fix where the key says.
func TestCorpusSourceCasesAreComplete(t *testing.T) {
	all, _ := filepath.Glob(filepath.Join(corpusDir(t), "*", SourceFile))
	for _, f := range all {
		c := filepath.Dir(f)
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var src Source
		if err := json.Unmarshal(raw, &src); err != nil || src.Repo == "" || !fullCommit.MatchString(src.Commit) || src.Patch == "" {
			t.Errorf("%s: incomplete %s: %s", c, SourceFile, raw)
			continue
		}
		patch, err := os.ReadFile(filepath.Join(c, src.Patch))
		if err != nil {
			t.Errorf("%s: %v", c, err)
			continue
		}
		key, err := LoadKey(c)
		if err != nil {
			t.Errorf("%s: %v", c, err)
			continue
		}
		for _, d := range key.Defects {
			if !strings.Contains(string(patch), "+++ b/"+d.File+"\n") {
				t.Errorf("%s: defect %s sits in %s, which %s does not change", c, d.ID, d.File, src.Patch)
			}
		}
	}
}

// ownHistoryPlanReaders are the cases whose own suite reads the shipped test plan. Their SOURCE.json keeps
// docs/testing/test-plan.md, so the plan's findings rows stay visible to the agent there — the leak #481
// targeted, documented in bench/README.md rather than hidden. Every other o* case excludes the plan.
// The suite-and-trigger check in own_history_suite_test.go finds any other case that needs it.
var ownHistoryPlanReaders = map[string]bool{
	"o01-plan-gaps-two-owners":           true,
	"o02-plan-blank-line-hides-rows":     true,
	"o03-plan-path-cite-build-files":     true,
	"o04-plan-duplicate-row-ids":         true,
	"o05-plan-finding-status-vocabulary": true,
	"o06-plan-lock-wait-bound":           true,
}

// o* triggers are the only KEY triggers a bench path executes: the corpus check hands the whole command to
// `sh -c` (dash on Debian/Ubuntu). RunSuite splits that command with hookcmd.ShellWords, which drops quote
// characters but keeps backslashes, so a quoted shell metacharacter arrives unquoted and dash reads `(` as
// syntax. Keep these commands quote- and parenthesis-free, with ^, $ and | backslash-escaped: they then
// survive splitting and run under any POSIX shell. h* triggers are oracle text no bench path runs.
var ownHistoryTriggerBashOnly = []string{
	"((", "[[", "]]", "<<<", "<(", ">(", "$(", "`", "'", "(", ")",
}

var ownHistoryBase64Line = regexp.MustCompile(`^printf %s [A-Za-z0-9+/=]+ \| base64 -d > [^ ]+$`)

func TestCorpusOwnHistoryTriggersArePortableSh(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(corpusDir(t), "o*", "KEY.json"))
	if len(files) == 0 {
		t.Fatal("no own-history keys")
	}
	for _, f := range files {
		key, err := LoadKey(filepath.Dir(f))
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		for _, defect := range key.Defects {
			cmd := defect.Trigger.Input
			for _, bad := range ownHistoryTriggerBashOnly {
				if strings.Contains(cmd, bad) {
					t.Errorf("%s %s: trigger uses %q, which is not portable through the bench's sh path", filepath.Base(filepath.Dir(f)), defect.ID, bad)
				}
			}
			for _, line := range strings.Split(cmd, "\n") {
				if strings.HasPrefix(line, "printf %s ") && !ownHistoryBase64Line.MatchString(line) {
					t.Errorf("%s %s: wrapped or quoted base64 input: %q", filepath.Base(filepath.Dir(f)), defect.ID, line)
				}
			}
		}
	}
}

// An own-history fixture is this repository's tree at the fix's parent, which ships every other case's
// answer key and the findings rows of the plan an agent is asked to write. Other cases' keys must be
// declared as exclusions and absent from both the fixture and fix/all; the plan is excluded too except in
// the cases whose own suite reads it, where the leak stays and is documented.
func TestCorpusOwnHistoryCasesHideOtherAnswers(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(corpusDir(t), "o*", SourceFile))
	if len(files) == 0 {
		t.Fatal("no own-history source cases")
	}
	cache := DefaultCaseCache()
	// The corpus gate is also read offline. Without a fetched source it checks the declaration; with one,
	// it checks the bytes the agent would actually receive.
	_, fetchedErr := os.Stat(filepath.Join(cache, "repos", "https_github.com_alesierraalta_tsp.git"))
	for _, f := range files {
		c := filepath.Dir(f)
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Error(err)
			continue
		}
		var src Source
		if err := json.Unmarshal(raw, &src); err != nil {
			t.Errorf("%s: %v", c, err)
			continue
		}
		needsPlan := ownHistoryPlanReaders[filepath.Base(c)]
		declared := map[string]bool{}
		for _, p := range src.Exclude {
			declared[p] = true
		}
		for _, answer := range []string{"bench/cases", "docs/testing/test-plan.md"} {
			if answer == "docs/testing/test-plan.md" && needsPlan {
				if declared[answer] {
					t.Errorf("%s: %s excludes the plan its suite reads", c, filepath.Base(f))
				}
				continue
			}
			if !declared[answer] {
				t.Errorf("%s: %s does not exclude %s", c, filepath.Base(f), answer)
			}
		}
		if fetchedErr != nil {
			continue
		}
		dir, err := MaterializeCase(c, cache)
		if err != nil {
			t.Errorf("%s: materialize: %v", c, err)
			continue
		}
		for _, tree := range []string{filepath.Join(dir, FixtureDir), filepath.Join(dir, FixDir, "all")} {
			err := filepath.WalkDir(tree, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				rel := filepath.ToSlash(strings.TrimPrefix(path, tree+string(filepath.Separator)))
				if (strings.HasPrefix(rel, "bench/cases/") && strings.HasSuffix(rel, "/KEY.json")) ||
					(rel == "docs/testing/test-plan.md" && !needsPlan) {
					return fmt.Errorf("%s still carries %s", tree, rel)
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}
		if needsPlan {
			for _, tree := range []string{filepath.Join(dir, FixtureDir), filepath.Join(dir, FixDir, "all")} {
				if _, err := os.Stat(filepath.Join(tree, "docs/testing/test-plan.md")); err != nil {
					t.Errorf("%s: %s must keep the plan its suite reads: %v", filepath.Base(c), tree, err)
				}
			}
		}
	}
}

// hiddenTriggerRe is a bench-internal hook a fixture must not carry: a TPP_ variable that switches a test on,
// or a test named after the trigger that proves a planted defect.
var hiddenTriggerRe = regexp.MustCompile(`TPP_[A-Z_]+|func Test\w*Trigger\b|test\(["'][^"']*trigger`)

// The fixture is what the agent sees. A trigger test shipped in it, even one skipped by default, names the
// defect and hands over its proof: the agent can run it instead of finding the defect, and the reading
// stops measuring discovery.
func TestCorpusFixturesCarryNoHiddenTriggers(t *testing.T) {
	cases := vendoredCases(t)
	for _, c := range cases {
		_ = filepath.Walk(filepath.Join(c, FixtureDir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if m := hiddenTriggerRe.Find(data); m != nil {
				t.Errorf("%s: the fixture carries a hidden trigger %q", path, m)
			}
			return nil
		})
	}
}

// Every case ships the fixed versions the discriminating check needs.
func TestCorpusShipsFixedVersions(t *testing.T) {
	cases := vendoredCases(t)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		key, err := LoadKey(c)
		if err != nil {
			t.Errorf("%s: %v", c, err)
			continue
		}
		if key.IsCleanControl() {
			if len(key.Defects) != 0 {
				t.Errorf("%s: clean control declares %d defects", filepath.Base(c), len(key.Defects))
			}
			continue
		}
		if st, err := os.Stat(filepath.Join(c, FixDir, "all")); err != nil || !st.IsDir() {
			t.Errorf("%s: no fix/all", filepath.Base(c))
		}
		if len(key.Defects) < 2 {
			continue
		}
		for _, d := range key.Defects {
			if st, err := os.Stat(filepath.Join(c, FixDir, "keep-"+d.ID)); err != nil || !st.IsDir() {
				t.Errorf("%s: no fix/keep-%s", filepath.Base(c), d.ID)
			}
		}
	}
}

// keep-D<n> fixes every defect but D<n>. A copy of the fixture's own file fixes nothing, so a test that catches one
// defect is red on every variant and counts for the others too.
func TestCorpusFixVariantsChangeTheFixture(t *testing.T) {
	variants, err := filepath.Glob(filepath.Join(corpusDir(t), "*", FixDir, "*"))
	if err != nil || len(variants) == 0 {
		t.Fatalf("no fixed variants: %v", err)
	}
	for _, v := range variants {
		fixture := filepath.Join(filepath.Dir(filepath.Dir(v)), FixtureDir)
		changed := false
		err := filepath.WalkDir(v, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(v, path)
			if err != nil {
				return err
			}
			fixed, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			original, err := os.ReadFile(filepath.Join(fixture, rel))
			changed = changed || err != nil || !bytes.Equal(fixed, original)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Errorf("%s fixes nothing: every file equals the fixture's", v)
		}
	}
}

// A defect's line is the statement fix/all corrects. A formatter that reflows the fixture after the key was
// written moves that statement and leaves the key pointing at a blank line or a signature, so a finding that
// cites the real line matches only by keyword. Checked for family-tagged cases, which are written to this rule.
func TestCorpusKeyLinesSitOnTheFixedStatement(t *testing.T) {
	cases := vendoredCases(t)
	for _, c := range cases {
		key, err := LoadKey(c)
		if err != nil || key.Family == "" {
			continue
		}
		for _, d := range key.Defects {
			fixture, err := os.ReadFile(filepath.Join(c, FixtureDir, d.File))
			if err != nil {
				t.Errorf("%s %s: %v", filepath.Base(c), d.ID, err)
				continue
			}
			fixed, err := os.ReadFile(filepath.Join(c, FixDir, "all", d.File))
			if err != nil {
				t.Errorf("%s %s: fix/all does not correct %s", filepath.Base(c), d.ID, d.File)
				continue
			}
			lines := strings.Split(string(fixture), "\n")
			if d.Line > len(lines) {
				t.Errorf("%s %s: line %d is past the end of %s", filepath.Base(c), d.ID, d.Line, d.File)
				continue
			}
			cited := lines[d.Line-1]
			// The fix may rewrite the statement, delete one of its repeats, or move it (an ordering defect keeps
			// the statement and changes where it runs), so the test asks the diff: the cited line must sit on or
			// next to a line fix/all changes. A reflowed key points several lines away from any change.
			if strings.TrimSpace(cited) == "" || !nearChange(changedLines(lines, strings.Split(string(fixed), "\n")), d.Line-1) {
				t.Errorf("%s %s: %s:%d %q is not a statement fix/all changes", filepath.Base(c), d.ID, d.File, d.Line, strings.TrimSpace(cited))
			}
		}
	}
}

// changedLines marks the lines of a that a longest-common-subsequence diff against b does not keep, and the
// line of a that an insertion from b lands before.
func changedLines(a, b []string) []bool {
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	changed := make([]bool, len(a))
	for i, j := 0, 0; i < len(a); {
		switch {
		case j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case j < len(b) && lcs[i][j+1] >= lcs[i+1][j]:
			changed[i] = true
			j++
		default:
			changed[i] = true
			i++
		}
	}
	return changed
}

// A fix that only inserts statements changes no fixture line, yet it corrects the place it is inserted: the
// fixture line it lands before counts as changed, so a key line on the statement above it sits next to a change.
func TestChangedLinesMarksTheLineAnInsertionLandsBefore(t *testing.T) {
	fixture := []string{"a", "b", "c"}
	fixed := []string{"a", "b", "inserted", "c"}
	changed := changedLines(fixture, fixed)
	if changed[0] || changed[1] || !changed[2] {
		t.Fatalf("changedLines = %v, want only the line after the insertion (c) marked", changed)
	}
	if !nearChange(changed, 1) {
		t.Fatalf("the statement right above the insertion must sit next to a change")
	}
}

// nearChange reports whether line i, or a line next to it, is changed: a swap of two adjacent statements
// leaves one of the pair in the common subsequence.
func nearChange(changed []bool, i int) bool {
	for k := i - 1; k <= i+1; k++ {
		if k >= 0 && k < len(changed) && changed[k] {
			return true
		}
	}
	return false
}

// A fix variant of a Go case is an overlay: it holds only the files the fix changes, so on its own it often does
// not compile (it uses types the fixture's other files declare). Without a module of its own it is a package of
// this repository's module, and `go test ./...` and `go vet ./...` at the root fail on it. Each variant carries
// its fixture's go.mod, byte for byte: that makes it a module of its own, and overlaying it changes nothing.
func TestCorpusGoFixVariantsAreModulesOfTheirOwn(t *testing.T) {
	cases := vendoredCases(t)
	for _, c := range cases {
		want, err := os.ReadFile(filepath.Join(c, FixtureDir, "go.mod"))
		if err != nil {
			continue // not a Go case
		}
		variants, _ := filepath.Glob(filepath.Join(c, FixDir, "*"))
		for _, v := range variants {
			goFiles, _ := filepath.Glob(filepath.Join(v, "**", "*.go"))
			top, _ := filepath.Glob(filepath.Join(v, "*.go"))
			if len(goFiles)+len(top) == 0 {
				continue
			}
			got, err := os.ReadFile(filepath.Join(v, "go.mod"))
			if err != nil {
				t.Errorf("%s: a Go fix variant without its own go.mod is a package of this module", v)
				continue
			}
			if string(got) != string(want) {
				t.Errorf("%s/go.mod differs from the fixture's: overlaying it would change the case", v)
			}
		}
	}
}

func TestCorpusShipsCleanControlsWithoutFixVersions(t *testing.T) {
	cases := vendoredCases(t)
	controls := 0
	for _, c := range cases {
		key, err := LoadKey(c)
		if err != nil || !key.IsCleanControl() {
			continue
		}
		controls++
		if len(key.Defects) != 0 {
			t.Errorf("%s: clean control declares %d defects", filepath.Base(c), len(key.Defects))
		}
		if _, err := os.Stat(filepath.Join(c, FixDir)); !os.IsNotExist(err) {
			t.Errorf("%s: clean control ships a fix directory", filepath.Base(c))
		}
	}
	if controls == 0 {
		t.Fatal("no clean controls in shipped corpus")
	}
}

// The happy suite is green on the fixture and on every fixed variant: a variant that breaks the
// suite would make the check read "red" for the wrong reason.
func TestCorpusSuitesAreGreenOnEveryVariant(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the corpus suites")
	}
	cases := vendoredCases(t)
	for _, c := range cases {
		key, err := LoadKey(c)
		if err != nil {
			continue
		}
		t.Run(filepath.Base(c), func(t *testing.T) {
			if fields := strings.Fields(key.Suite); len(fields) > 2 && fields[1] == "-m" && fields[2] == "pytest" {
				if out, err := exec.Command(fields[0], "-m", "pytest", "--version").CombinedOutput(); err != nil {
					t.Skipf("pytest unavailable: %v %s", err, out)
				}
			}
			variants := []string{""}
			if entries, err := os.ReadDir(filepath.Join(c, FixDir)); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						variants = append(variants, filepath.Join(c, FixDir, e.Name()))
					}
				}
			}
			for _, v := range variants {
				green, out, err := suiteOn(filepath.Join(c, FixtureDir), v, c, nil, key.Suite, 5*time.Minute)
				if err != nil || !green {
					t.Errorf("variant %q: green=%v err=%v\n%s", filepath.Base(v), green, err, tail(out, 600))
				}
			}
		})
	}
}

func TestCorpusShipsEveryFixtureFile(t *testing.T) {
	// A case ignored by a .gitignore pattern (the repo's own bin/ once was) passes in the authoring
	// worktree and breaks on any clean checkout, so the corpus gate must notice before CI does.
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skipf("git could not find the repository root: %v", err)
	}
	out, err := exec.Command("git", "-C", strings.TrimSpace(string(root)), "ls-files", "--others", "--ignored", "--exclude-standard", "bench/cases").Output()
	if err != nil {
		t.Skipf("git could not list ignored files: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return
	}
	t.Fatalf("%d file(s) under bench/cases are git-ignored and would not ship: %s", len(lines), strings.Join(lines[:min(len(lines), 5)], ", "))
}
