package assets

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/alesierraalta/rdd-plus/internal/buildinfo"
)

var expected = []string{
	"appsec-adversarial-auditor", "ask-or-research", "clean-architecture-audit", "database-persistence-testing",
	"dependency-legitimacy", "docker-test-containers", "exploit-testing", "implementation-theater",
	"no-excess-tests", "purpose-first", "real-run-validation", "runtime-reliability-testing", "silent-degradation",
	"test-strategy",
}

func TestEverySkillIsEmbeddedWithAMatchingName(t *testing.T) {
	names := SkillNames()
	if len(names) != len(expected) {
		t.Fatalf("embedded %d skills, want %d: %v", len(names), len(expected), names)
	}
	nameLine := regexp.MustCompile(`(?m)^name:\s*"?([a-z0-9-]+)"?\s*$`)
	for i, name := range expected {
		t.Run(name, func(t *testing.T) {
			if names[i] != name {
				t.Fatalf("position %d is %q, want %q", i, names[i], name)
			}
			data, err := fs.ReadFile(Skills(), name+"/SKILL.md")
			if err != nil {
				t.Fatalf("SKILL.md missing: %v", err)
			}
			m := nameLine.FindSubmatch(data)
			if m == nil || string(m[1]) != name {
				t.Fatalf("frontmatter name does not match directory: %q", m)
			}
		})
	}
}

// The skill tells a session which binary it was written for; the two versions must move together,
// or a session cannot tell whether the tool it has is the tool the skill expects.
func TestSkillNamesTheRddPlusVersionItRequires(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	field := regexp.MustCompile(`(?m)^\s*requires_rdd_plus:\s*"?([0-9]+\.[0-9]+\.[0-9]+)"?\s*$`).FindSubmatch(data)
	if field == nil {
		t.Fatalf("test-strategy frontmatter has no requires_rdd_plus; this build is %s", buildinfo.Version)
	}
	if got := string(field[1]); got != buildinfo.Version {
		t.Fatalf("test-strategy requires rdd-plus %s, but this build is %s", got, buildinfo.Version)
	}
	if !strings.Contains(string(data), "make build") ||
		!strings.Contains(string(data), "go install github.com/alesierraalta/rdd-plus/cmd/rdd-plus@latest") {
		t.Fatalf("test-strategy requires rdd-plus %s but names no install path", buildinfo.Version)
	}
}

func TestNoRunArtifactsAreEmbedded(t *testing.T) {
	banned := regexp.MustCompile(`(^|/)(__pycache__|\.runs|results)(/|$)`)
	err := fs.WalkDir(Skills(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if banned.MatchString(p) {
			t.Errorf("run artifact embedded: %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// F24: every number `plan gaps` prints is read from the plan's own cells, so a status saying a sibling was
// invoked is believed even when nothing can prove it, and an inline run of a sibling is indistinguishable from a
// skipped one. The mitigation is disclosure, and this skill is what tells the session to write it: the routing
// ledger entry for an invoked sibling has to say which mode it ran in. This pins that rule, because its removal
// is what puts the plan back to reporting coverage nobody can check. The words are checked inside the clause that
// carries the rule: `routing ledger` and `skipped` read as ordinary prose elsewhere in the skill, so a document
// that lost the rule could still carry every word of it.
func TestStrategySkillRequiresTheInvocationModeInTheRoutingLedger(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	rule := routingLedgerRule(string(data))
	if rule == "" {
		t.Fatalf("test-strategy no longer carries the routing-ledger rule")
	}
	for _, want := range []struct{ phrase, contract string }{
		{"`contributed rows`", "the entry an invoked sibling has to carry"},
		{"`invoked`", "the verdict that separates a sibling that ran from one that did not"},
		{"`skipped`", "the other entry the same ledger rule has to carry"},
		{"reason", "the reason every entry owes, so a verdict without one is not the contract"},
		{"`inline: <path to its SKILL.md>`", "the mode an inline run has to report, which is the only thing that separates it from a skipped one"},
	} {
		if !strings.Contains(rule, want.phrase) {
			t.Errorf("the routing-ledger rule no longer names %s: %s", want.phrase, want.contract)
		}
	}
}

// routingLedgerRule returns the parenthetical clause that carries the routing-ledger rule, with the
// document's wrapping collapsed so a reflowed line does not decide whether the rule is found.
func routingLedgerRule(doc string) string {
	flat := strings.Join(strings.Fields(doc), " ")
	start := strings.Index(flat, "routing ledger (")
	if start < 0 {
		return ""
	}
	rule := flat[start:]
	if end := strings.Index(rule, ")"); end >= 0 {
		return rule[:end]
	}
	return rule
}
