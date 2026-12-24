package findings_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

const (
	integrationF1    = "package cov\n\nfunc F() int { return 1 }\n"
	integrationF2    = "package cov\n\nfunc F() int { return 2 }\n"
	integrationF3    = "package cov\n\nfunc F() int { return 3 }\n"
	integrationFTest = "package cov\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { if F() != 2 { t.Fatal(F()) } }\n"
)

// integrationRemoteDevRepo creates a repository whose remote default is main and whose dev branch
// already holds three production files that a branch cut from dev must not answer for.
func integrationRemoteDevRepo(t *testing.T) string {
	t.Helper()
	dir, _ := newRemoteRepo(t, map[string]string{"f.go": integrationF1})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "other1.go", "package cov\n\nfunc Other1() int { return 1 }\n")
	put(t, dir, "other2.go", "package cov\n\nfunc Other2() int { return 2 }\n")
	put(t, dir, "other3.go", "package cov\n\nfunc Other3() int { return 3 }\n")
	covCommitAll(t, dir, "dev work")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")
	command(t, dir, "git", "remote", "set-head", "origin", "main")
	return dir
}

func integrationFeatureFromDev(t *testing.T, dir, branch string) {
	t.Helper()
	command(t, dir, "git", "checkout", "-q", "-b", branch, "origin/dev")
	put(t, dir, "f.go", integrationF2)
	put(t, dir, "f_test.go", integrationFTest)
	covCommitAll(t, dir, "feature changes f")
}

func integrationRecord(t *testing.T, dir, since string) {
	t.Helper()
	out, code := findings.Record(dir, "go test ./...", since, wait)
	if code == 2 || code == 3 {
		t.Fatalf("record --since %q exit=%d out=%q", since, code, out)
	}
}

func TestIntegrationBranchFromRemoteDevRecordedSinceIsCoveredEverywhere(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")

	// Before recording, only the branch's own change is owed; dev's files are already held.
	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"f.go"}) {
		t.Fatalf("before record coverage: exit=%d ans=%+v", code, ans)
	}
	out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if guard != findings.ExitPushBlock || !strings.Contains(out, "f.go") || strings.Contains(out, "other1.go") {
		t.Fatalf("before record push guard = (%q, %d), want block only f.go", out, guard)
	}

	integrationRecord(t, dir, "origin/dev")
	ans, code = findings.Coverage(dir, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered || ans.Round != 1 {
		t.Fatalf("after record coverage: exit=%d ans=%+v", code, ans)
	}
	next, nextCode := findings.Next(dir, wait)
	if nextCode == findings.ExitUnknown || next.Next == findings.NextError {
		t.Fatalf("after record next failed: code=%d ans=%+v", nextCode, next)
	}
	if nextCode != 0 || next.Next != findings.NextDone {
		t.Fatalf("after record next = %q code=%d, want done; ans=%+v", next.Next, nextCode, next)
	}
	out, guard = findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if guard != findings.ExitPushAllow || out != "" {
		t.Fatalf("after record push guard = (%q, %d), want allowed", out, guard)
	}
}

func TestIntegrationNoSinceAndAlreadyPushedBranchNewCommit(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")

	// No --since still measures against what the remote already holds.
	integrationRecord(t, dir, "")
	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("no --since coverage: exit=%d ans=%+v", code, ans)
	}
	if next, nextCode := findings.Next(dir, wait); nextCode != 0 || next.Next != findings.NextDone {
		t.Fatalf("no --since next = %q code=%d, want done; ans=%+v", next.Next, nextCode, next)
	}
	if out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"}); guard != findings.ExitPushAllow || out != "" {
		t.Fatalf("no --since push guard = (%q, %d), want allowed", out, guard)
	}

	// Push the branch so origin/feature now exists at the recorded commit, then add a new commit.
	command(t, dir, "git", "push", "-q", "origin", "feature")
	command(t, dir, "git", "fetch", "-q", "origin")
	put(t, dir, "g.go", "package cov\n\nfunc G() int { return 1 }\n")
	covCommitAll(t, dir, "add g")

	ans, code = findings.Coverage(dir, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"g.go"}) {
		t.Fatalf("pushed branch new commit coverage: exit=%d ans=%+v", code, ans)
	}
	out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if guard != findings.ExitPushBlock || !strings.Contains(out, "g.go") || strings.Contains(out, "other1.go") || strings.Contains(out, "f.go") {
		t.Fatalf("pushed branch new commit guard = (%q, %d), want block only g.go", out, guard)
	}

	// Recording the new commit still measures against the remote's other branches, not origin/feature.
	integrationRecord(t, dir, "origin/dev")
	if ans, code = findings.Coverage(dir, ""); code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("after recording new commit coverage: exit=%d ans=%+v", code, ans)
	}
	if out, guard = findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"}); guard != findings.ExitPushAllow || out != "" {
		t.Fatalf("after recording new commit guard = (%q, %d), want allowed", out, guard)
	}
}

func TestIntegrationOwnRemoteCopyDoesNotCountAsAlreadyHeld(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")

	// Push unchecked work once; origin/feature must not make the branch owe nothing.
	command(t, dir, "git", "push", "-q", "origin", "feature")
	command(t, dir, "git", "fetch", "-q", "origin")
	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"f.go"}) {
		t.Fatalf("unchecked pushed branch coverage: exit=%d ans=%+v", code, ans)
	}
	out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if guard != findings.ExitPushBlock || !strings.Contains(out, "f.go") || strings.Contains(out, "other1.go") {
		t.Fatalf("unchecked pushed branch guard = (%q, %d), want block only f.go", out, guard)
	}

	integrationRecord(t, dir, "origin/dev")
	if ans, code = findings.Coverage(dir, ""); code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("after recording pushed branch coverage: exit=%d ans=%+v", code, ans)
	}
	if out, guard = findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"}); guard != findings.ExitPushAllow || out != "" {
		t.Fatalf("after recording pushed branch guard = (%q, %d), want allowed", out, guard)
	}
}

func TestIntegrationLaterMergeOfOriginDevAsksNothingNew(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")
	integrationRecord(t, dir, "origin/dev")

	command(t, dir, "git", "checkout", "-q", "dev")
	put(t, dir, "devnew.go", "package cov\n\nfunc DevNew() int { return 1 }\n")
	put(t, dir, "devnew_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestDevNew(t *testing.T) { if DevNew() != 1 { t.Fatal(DevNew()) } }\n")
	covCommitAll(t, dir, "dev advances")
	command(t, dir, "git", "push", "-q", "origin", "dev")
	command(t, dir, "git", "checkout", "-q", "feature")
	command(t, dir, "git", "merge", "-q", "--no-ff", "--no-edit", "origin/dev")
	command(t, dir, "git", "fetch", "-q", "origin")

	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("after merging origin/dev coverage: exit=%d ans=%+v", code, ans)
	}
	if out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"}); guard != findings.ExitPushAllow || out != "" {
		t.Fatalf("after merging origin/dev guard = (%q, %d), want allowed", out, guard)
	}
	next, nextCode := findings.Next(dir, wait)
	if nextCode != 0 || next.Next != findings.NextDone {
		t.Fatalf("after merging origin/dev next = %q code=%d, want done; ans=%+v", next.Next, nextCode, next)
	}
}

func TestIntegrationPartialRoundOfOwnCommitsStaysPartial(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	command(t, dir, "git", "checkout", "-q", "-b", "feature", "origin/dev")
	put(t, dir, "a.go", "package cov\n\nfunc A() int { return 1 }\n")
	put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 1 { t.Fatal(A()) } }\n")
	first := covCommitAll(t, dir, "own commit a")
	put(t, dir, "b.go", "package cov\n\nfunc B() int { return 1 }\n")
	put(t, dir, "b_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { if B() != 1 { t.Fatal(B()) } }\n")
	covCommitAll(t, dir, "own commit b")

	// The round starts after the first own commit, leaving that commit's source out of scope.
	integrationRecord(t, dir, first)
	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitUnknown || ans.State != findings.CoverageUnknown || !strings.Contains(ans.Reason, "partial scope") {
		t.Fatalf("partial own commits coverage: exit=%d ans=%+v", code, ans)
	}
}

func TestIntegrationNewChangeAfterRoundNamesOnlyThatFile(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")
	integrationRecord(t, dir, "origin/dev")

	put(t, dir, "f.go", integrationF3)
	covCommitAll(t, dir, "second unchecked change to f")
	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"f.go"}) {
		t.Fatalf("new own change coverage: exit=%d ans=%+v", code, ans)
	}
	out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if guard != findings.ExitPushBlock || !strings.Contains(out, "f.go") {
		t.Fatalf("new own change guard = (%q, %d), want block f.go", out, guard)
	}
	for _, published := range []string{"other1.go", "other2.go", "other3.go"} {
		if strings.Contains(out, published) {
			t.Errorf("guard must not name already-held %s:\n%s", published, out)
		}
	}
}

func TestIntegrationStackedBranchUsesPushedBaseFeatureAsHeld(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	command(t, dir, "git", "checkout", "-q", "-b", "base-feature", "origin/dev")
	put(t, dir, "a.go", "package cov\n\nfunc A() int { return 1 }\n")
	put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 1 { t.Fatal(A()) } }\n")
	covCommitAll(t, dir, "base feature a")
	command(t, dir, "git", "push", "-q", "-u", "origin", "base-feature")
	command(t, dir, "git", "fetch", "-q", "origin")

	command(t, dir, "git", "checkout", "-q", "-b", "stacked", "origin/base-feature")
	put(t, dir, "b.go", "package cov\n\nfunc B() int { return 1 }\n")
	put(t, dir, "b_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { if B() != 1 { t.Fatal(B()) } }\n")
	covCommitAll(t, dir, "stacked b")

	out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "stacked"})
	if guard != findings.ExitPushBlock || !strings.Contains(out, "b.go") || strings.Contains(out, "a.go") || strings.Contains(out, "other1.go") {
		t.Fatalf("stacked push before record = (%q, %d), want block only b.go", out, guard)
	}
	integrationRecord(t, dir, "origin/base-feature")
	if ans, code := findings.Coverage(dir, ""); code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("stacked coverage after record: exit=%d ans=%+v", code, ans)
	}
	if out, guard = findings.PushGuard([]string{"-C", dir, "push", "origin", "stacked"}); guard != findings.ExitPushAllow || out != "" {
		t.Fatalf("stacked push after record = (%q, %d), want allowed", out, guard)
	}
}

func TestIntegrationDefaultBranchAndExplicitBaseKeepTheirMeaning(t *testing.T) {
	t.Run("working directly on the default branch", func(t *testing.T) {
		dir := integrationRemoteDevRepo(t)
		command(t, dir, "git", "checkout", "-q", "main")
		put(t, dir, "f.go", integrationF2)
		put(t, dir, "f_test.go", integrationFTest)
		covCommitAll(t, dir, "direct main change")

		if out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "main"}); guard != findings.ExitPushBlock || !strings.Contains(out, "f.go") {
			t.Fatalf("direct main guard before record = (%q, %d), want block f.go", out, guard)
		}
		integrationRecord(t, dir, "")
		ans, code := findings.Coverage(dir, "")
		if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
			t.Fatalf("direct main coverage: exit=%d ans=%+v", code, ans)
		}
		if out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "main"}); guard != findings.ExitPushAllow || out != "" {
			t.Fatalf("direct main guard after record = (%q, %d), want allowed", out, guard)
		}
	})

	t.Run("explicit --base compares against the named ref", func(t *testing.T) {
		dir := integrationRemoteDevRepo(t)
		integrationFeatureFromDev(t, dir, "feature")
		integrationRecord(t, dir, "origin/dev")

		if ans, code := findings.Coverage(dir, "origin/dev"); code != findings.ExitCovered {
			t.Fatalf("explicit --base origin/dev: exit=%d ans=%+v", code, ans)
		}
		ans, code := findings.Coverage(dir, "main")
		if code != findings.ExitNotCovered || !slices.Contains(ans.UncoveredFiles, "other1.go") {
			t.Fatalf("explicit --base main must still compare with main: exit=%d ans=%+v", code, ans)
		}
	})
}

func TestIntegrationChildBranchDoesNotHideParentDebt(t *testing.T) {
	t.Run("child ahead of parent", func(t *testing.T) {
		dir := integrationRemoteDevRepo(t)
		command(t, dir, "git", "checkout", "-q", "-b", "feat/parent", "origin/dev")
		put(t, dir, "p.go", "package cov\n\nfunc P() int { return 1 }\n")
		covCommitAll(t, dir, "parent p")
		command(t, dir, "git", "push", "-q", "-u", "origin", "feat/parent")
		command(t, dir, "git", "checkout", "-q", "-b", "feat/child", "feat/parent")
		put(t, dir, "c.go", "package cov\n\nfunc C() int { return 1 }\n")
		covCommitAll(t, dir, "child c")
		command(t, dir, "git", "push", "-q", "-u", "origin", "feat/child")
		command(t, dir, "git", "checkout", "-q", "feat/parent")

		ans, code := findings.Coverage(dir, "")
		if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"p.go"}) {
			t.Fatalf("parent with pushed child coverage: exit=%d ans=%+v", code, ans)
		}
		out, guard := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat/parent"})
		if guard != findings.ExitPushBlock || !strings.Contains(out, "p.go") || strings.Contains(out, "c.go") {
			t.Fatalf("parent with pushed child guard = (%q, %d), want block only p.go", out, guard)
		}
	})

	t.Run("child cut from own remote tip after parent advances", func(t *testing.T) {
		dir := integrationRemoteDevRepo(t)
		command(t, dir, "git", "checkout", "-q", "-b", "feat/parent", "origin/dev")
		put(t, dir, "p1.go", "package cov\n\nfunc P1() int { return 1 }\n")
		covCommitAll(t, dir, "parent p1")
		command(t, dir, "git", "push", "-q", "-u", "origin", "feat/parent")
		command(t, dir, "git", "checkout", "-q", "-b", "feat/child", "feat/parent")
		put(t, dir, "c.go", "package cov\n\nfunc C() int { return 1 }\n")
		covCommitAll(t, dir, "child c")
		command(t, dir, "git", "push", "-q", "-u", "origin", "feat/child")
		command(t, dir, "git", "checkout", "-q", "feat/parent")
		put(t, dir, "p2.go", "package cov\n\nfunc P2() int { return 2 }\n")
		covCommitAll(t, dir, "parent p2")

		ans, code := findings.Coverage(dir, "")
		if code != findings.ExitNotCovered || !slices.Contains(ans.UncoveredFiles, "p1.go") || !slices.Contains(ans.UncoveredFiles, "p2.go") {
			t.Fatalf("advanced parent with child from own remote tip coverage: exit=%d ans=%+v", code, ans)
		}
		if slices.Contains(ans.UncoveredFiles, "c.go") {
			t.Fatalf("parent must not owe child's c.go: %+v", ans)
		}
	})
}

func TestIntegrationEqualNonIntegrationBranchDoesNotHideDebt(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")
	integrationRecord(t, dir, "origin/dev")
	command(t, dir, "git", "branch", "mirror", "feature")
	command(t, dir, "git", "push", "-q", "origin", "mirror")

	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("covered branch with an equal non-integration remote branch: exit=%d ans=%+v", code, ans)
	}
}

func TestIntegrationMergedIntoIntegrationIsNothingToCover(t *testing.T) {
	for _, integration := range []string{"dev", "develop"} {
		t.Run(integration, func(t *testing.T) {
			dir := integrationRemoteDevRepo(t)
			if integration != "dev" {
				command(t, dir, "git", "checkout", "-q", "-b", integration, "origin/dev")
				command(t, dir, "git", "push", "-q", "-u", "origin", integration)
			}
			integrationFeatureFromDev(t, dir, "feature")
			command(t, dir, "git", "checkout", "-q", integration)
			command(t, dir, "git", "merge", "-q", "--no-ff", "--no-edit", "feature")
			command(t, dir, "git", "push", "-q", "origin", integration)
			command(t, dir, "git", "checkout", "-q", "feature")

			// A non-integration branch also containing the feature tip must not hide that the
			// integration branch already holds it.
			command(t, dir, "git", "branch", "mirror", "feature")
			command(t, dir, "git", "push", "-q", "origin", "mirror")

			ans, code := findings.Coverage(dir, "")
			if code != findings.ExitNothingToCover || ans.State != findings.CoverageNothingToCover {
				t.Fatalf("feature merged into origin/%s: exit=%d ans=%+v", integration, code, ans)
			}
		})
	}
}

func TestIntegrationStackedChildOwesOnlyItsOwnCommits(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	command(t, dir, "git", "checkout", "-q", "-b", "feat/parent", "origin/dev")
	put(t, dir, "f.go", integrationF2)
	put(t, dir, "f_test.go", integrationFTest)
	covCommitAll(t, dir, "parent changes f")
	command(t, dir, "git", "push", "-q", "-u", "origin", "feat/parent")
	command(t, dir, "git", "checkout", "-q", "-b", "feat/child", "origin/feat/parent")
	put(t, dir, "f.go", integrationF3)
	put(t, dir, "f_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { if F() != 3 { t.Fatal(F()) } }\n")
	covCommitAll(t, dir, "child changes f again")

	integrationRecord(t, dir, "origin/feat/parent")
	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("stacked child recorded --since origin/feat/parent: exit=%d ans=%+v", code, ans)
	}
}

func TestIntegrationBranchDoesNotCountForItself(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	// integrationRemoteDevRepo leaves us on dev at origin/dev; add a local commit on dev.
	put(t, dir, "other1.go", "package cov\n\nfunc Other1() int { return 9 }\n")
	covCommitAll(t, dir, "local dev work")

	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitNotCovered || ans.State == findings.CoverageNothingToCover || !slices.Contains(ans.UncoveredFiles, "other1.go") {
		t.Fatalf("judging dev itself must keep today's answer: exit=%d ans=%+v", code, ans)
	}
}

func TestIntegrationParentAdvancedAfterChildCutOwesMore(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	command(t, dir, "git", "checkout", "-q", "-b", "feat/parent", "origin/dev")
	put(t, dir, "p1.go", "package cov\n\nfunc P1() int { return 1 }\n")
	covCommitAll(t, dir, "parent p1")
	// Push only the child, so the parent has no own remote copy to point at.
	command(t, dir, "git", "checkout", "-q", "-b", "feat/child", "feat/parent")
	put(t, dir, "c.go", "package cov\n\nfunc C() int { return 1 }\n")
	covCommitAll(t, dir, "child c")
	command(t, dir, "git", "push", "-q", "-u", "origin", "feat/child")
	command(t, dir, "git", "checkout", "-q", "feat/parent")
	put(t, dir, "p2.go", "package cov\n\nfunc P2() int { return 2 }\n")
	covCommitAll(t, dir, "parent p2")

	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitNotCovered || !slices.Contains(ans.UncoveredFiles, "p1.go") || !slices.Contains(ans.UncoveredFiles, "p2.go") {
		t.Fatalf("parent advanced after child cut: exit=%d ans=%+v", code, ans)
	}
	if slices.Contains(ans.UncoveredFiles, "c.go") {
		t.Fatalf("parent must not owe child's c.go: %+v", ans)
	}
}

func TestIntegrationNothingToCoverNamesBase(t *testing.T) {
	dir := integrationRemoteDevRepo(t)
	integrationFeatureFromDev(t, dir, "feature")
	command(t, dir, "git", "checkout", "-q", "dev")
	command(t, dir, "git", "merge", "-q", "--no-ff", "--no-edit", "feature")
	command(t, dir, "git", "push", "-q", "origin", "dev")
	command(t, dir, "git", "checkout", "-q", "feature")

	ans, code := findings.Coverage(dir, "")
	if code != findings.ExitNothingToCover || ans.State != findings.CoverageNothingToCover {
		t.Fatalf("merged feature coverage: exit=%d ans=%+v", code, ans)
	}
	if ans.Base == "" {
		t.Fatalf("nothing_to_cover answer must name its base: %+v", ans)
	}
	if !strings.Contains(ans.Base, "dev") {
		t.Fatalf("nothing_to_cover base should name origin/dev, got %q", ans.Base)
	}
}

func TestCoverageGitCallCountDoesNotGrowWithBranchesOrCommits(t *testing.T) {
	newFeature := func() string {
		dir := integrationRemoteDevRepo(t)
		integrationFeatureFromDev(t, dir, "feature")
		return dir
	}
	fewBranches := newFeature()
	manyBranches := newFeature()
	mainSHA := command(t, manyBranches, "git", "rev-parse", "main")
	var input bytes.Buffer
	for i := 0; i < 475; i++ {
		fmt.Fprintf(&input, "create refs/remotes/origin/b%03d %s\n", i, mainSHA)
	}
	runGitInput(t, manyBranches, input.String(), "update-ref", "--stdin")

	fewCommits := newFeature()
	manyCommits := newFeature()
	for i := 0; i < 19; i++ {
		put(t, manyCommits, "f.go", fmt.Sprintf("package cov\n\nfunc F() int { return %d }\n", i+3))
		covCommitAll(t, manyCommits, fmt.Sprintf("extra commit %d", i))
	}

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapperDir := t.TempDir()
	logPath := filepath.Join(wrapperDir, "calls.log")
	script := "#!/bin/sh\nprintf 'x\\n' >> '" + logPath + "'\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(wrapperDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapperDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	count := func(repo string) int {
		if err := os.WriteFile(logPath, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		ans, code := findings.Coverage(repo, "")
		if code != findings.ExitNotCovered || ans.State != findings.CoverageNotCovered {
			t.Fatalf("counting coverage = exit=%d state=%s ans=%+v", code, ans.State, ans)
		}
		b, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}

	fewBCount, manyBCount := count(fewBranches), count(manyBranches)
	fewCCount, manyCCount := count(fewCommits), count(manyCommits)
	t.Logf("git calls: 1 branch=%d, 476 branches=%d; 1 commit=%d, 20 commits=%d", fewBCount, manyBCount, fewCCount, manyCCount)
	if fewBCount != manyBCount {
		t.Errorf("git calls grew with branch count: %d -> %d", fewBCount, manyBCount)
	}
	if fewCCount != manyCCount {
		t.Errorf("git calls grew with commit count: %d -> %d", fewCCount, manyCCount)
	}
}
