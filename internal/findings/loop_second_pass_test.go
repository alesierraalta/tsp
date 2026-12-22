package findings_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/findings"
)

const secondPassFeatureID = "second-pass"

func enableSecondPass(t *testing.T) {
	t.Helper()
	if _, err := feature.Set(secondPassFeatureID, true); err != nil {
		t.Fatalf("enable %s: %v", secondPassFeatureID, err)
	}
}

func rawStoredLoop(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(registryFile(t))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Loop map[string]any `json:"loop"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || raw.Loop == nil {
		t.Fatalf("raw stored loop: %s %v", data, err)
	}
	return raw.Loop
}

func assertNoSecondPassKey(t *testing.T) {
	t.Helper()
	if _, exists := rawStoredLoop(t)["second_pass"]; exists {
		t.Fatalf("stored loop unexpectedly carries second_pass: %v", rawStoredLoop(t))
	}
}

func assertSecondPassStored(t *testing.T, want bool, wantPending string, wantRounds int) {
	t.Helper()
	raw := rawStoredLoop(t)
	got, _ := raw["second_pass"].(bool)
	if got != want {
		t.Fatalf("stored loop second_pass = %v (%#v), want %v", got, raw["second_pass"], want)
	}
	loop := storedLoop(t)
	if loop.Pending != wantPending {
		t.Fatalf("stored loop pending = %q, want %q", loop.Pending, wantPending)
	}
	if len(loop.Rounds) != wantRounds {
		t.Fatalf("stored loop rounds = %d, want %d (%+v)", len(loop.Rounds), wantRounds, loop.Rounds)
	}
}

func TestSecondPassOffMatchesPreviousBehavior(t *testing.T) {
	t.Run("open findings", func(t *testing.T) {
		d := repo(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		a := next(t, d, 1)
		if a.Next != findings.NextFix || a.Round != 1 || len(a.Items) != 1 || a.Items[0].ID != "F1" || a.Scope != nil {
			t.Fatalf("answer = %+v, want fix round 1 with F1", a)
		}
		assertNoSecondPassKey(t)
	})
	t.Run("zero findings", func(t *testing.T) {
		d := repo(t)
		put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestZero(t *testing.T) { if Value() != 0 { t.Fatal(\"no\") } }\n")
		if out, code := recordSuite(t, d, ""); code != 1 || out != "no defect witnesses recorded\n" {
			t.Fatalf("record exit=%d: %q", code, out)
		}
		a := next(t, d, 0)
		if a.Next != findings.NextDone || a.Round != 1 || len(a.Items) != 0 {
			t.Fatalf("answer = %+v, want done round 1", a)
		}
		assertNoSecondPassKey(t)
	})
}

func TestSecondPassOnWithOpenFindings(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	head := command(t, d, "git", "rev-parse", "HEAD")

	a := next(t, d, 1)
	if a.Next != findings.NextTSP || a.Round != 2 || a.MaxRounds != findings.MaxRounds || a.Scope != nil || a.Tree != head {
		t.Fatalf("answer = %+v, want tsp round 2 with nil scope at %s", a, head)
	}
	for _, want := range []string{"example.invalid/sample.TestPromise", "Keep those tests as they are", "Finding no new defect is a valid result."} {
		if !strings.Contains(a.Message, want) {
			t.Fatalf("message missing %q:\n%s", want, a.Message)
		}
	}
	assertSecondPassStored(t, true, head, 1)
}

func TestSecondPassOnWithZeroFindings(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestZero(t *testing.T) { if Value() != 0 { t.Fatal(\"no\") } }\n")
	if out, code := recordSuite(t, d, ""); code != 1 || out != "no defect witnesses recorded\n" {
		t.Fatalf("record exit=%d: %q", code, out)
	}
	head := command(t, d, "git", "rev-parse", "HEAD")

	a := next(t, d, 1)
	if a.Next != findings.NextTSP || a.Round != 2 || a.MaxRounds != findings.MaxRounds || a.Scope != nil || a.Tree != head || len(a.Items) != 0 {
		t.Fatalf("answer = %+v, want tsp round 2 with zero items and nil scope at %s", a, head)
	}
	for _, want := range []string{"no test failing on the unmodified code", "finding none is a valid result."} {
		if !strings.Contains(a.Message, want) {
			t.Fatalf("message missing %q:\n%s", want, a.Message)
		}
	}
	assertSecondPassStored(t, true, head, 1)
}

func TestSecondPassAskedTwiceRepeatsWithoutRecording(t *testing.T) {
	t.Run("open findings", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		head := command(t, d, "git", "rev-parse", "HEAD")

		first := next(t, d, 1)
		second := next(t, d, 1)
		if first.Next != findings.NextTSP || second.Next != findings.NextTSP ||
			first.Round != 2 || second.Round != 2 ||
			first.Message != second.Message || first.Reason != second.Reason ||
			first.Tree != head || second.Tree != head {
			t.Fatalf("repeated answer changed:\nfirst:  %+v\nsecond: %+v", first, second)
		}
		assertSecondPassStored(t, true, head, 1)
	})
	t.Run("zero findings", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestZero(t *testing.T) { if Value() != 0 { t.Fatal(\"no\") } }\n")
		if _, code := recordSuite(t, d, ""); code != 1 {
			t.Fatalf("record exit=%d", code)
		}
		head := command(t, d, "git", "rev-parse", "HEAD")

		first := next(t, d, 1)
		second := next(t, d, 1)
		if first.Next != findings.NextTSP || second.Next != findings.NextTSP ||
			first.Round != 2 || second.Round != 2 ||
			first.Message != second.Message || first.Reason != second.Reason ||
			first.Tree != head || second.Tree != head {
			t.Fatalf("repeated answer changed:\nfirst:  %+v\nsecond: %+v", first, second)
		}
		assertSecondPassStored(t, true, head, 1)
	})
}

func TestSecondPassSkippedWhenSourceChangedAfterRoundOne(t *testing.T) {
	t.Run("open findings go straight to fix", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		put(t, d, "value.go", "package sample\nfunc Value() int { return 2 }\n")
		commitPending(t, d)

		a := next(t, d, 1)
		if a.Next != findings.NextFix || a.Round != 1 || len(a.Items) != 1 || a.Items[0].ID != "F1" {
			t.Fatalf("answer = %+v, want fix round 1 without second pass", a)
		}
		assertNoSecondPassKey(t)
	})
	t.Run("zero findings run focused round", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestZero(t *testing.T) { if Value() != 0 { t.Fatal(\"no\") } }\n")
		if _, code := recordSuite(t, d, ""); code != 1 {
			t.Fatalf("record exit=%d", code)
		}
		put(t, d, "value.go", "package sample\nfunc Value() int { return 0 }\nfunc Extra() int { return 1 }\n")
		commitPending(t, d)

		a := next(t, d, 1)
		if a.Next != findings.NextTSP || a.Round != 2 || a.Scope == nil || !reflect.DeepEqual(a.Scope.Paths, []string{"value.go"}) {
			t.Fatalf("answer = %+v, want focused tsp round 2 on value.go", a)
		}
		assertNoSecondPassKey(t)
	})
}

func TestSecondPassFindsNewDefect(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "other.go", "package sample\nfunc Other() int { return 0 }\n")
	put(t, d, "value_test.go", redTest)
	commitPending(t, d)
	record(t, d)

	a := next(t, d, 1)
	if a.Next != findings.NextTSP || a.Round != 2 || !strings.Contains(a.Message, "example.invalid/sample.TestPromise") {
		t.Fatalf("second pass = %+v", a)
	}
	round1 := a.Tree

	put(t, d, "other_test.go", "package sample\nimport \"testing\"\n// Keeps the other promise.\nfunc TestOther(t *testing.T) { if Other() != 2 { t.Fatal(\"other broken\") } }\n")
	commitPending(t, d)
	out, code := recordSuite(t, d, "")
	if code != 0 || out != "F2 recorded other_test.go example.invalid/sample.TestOther\n" {
		t.Fatalf("record round 2 exit=%d: %q", code, out)
	}
	assertSecondPassStored(t, true, "", 2)
	loop := storedLoop(t)
	if loop.Rounds[1].N != 2 || loop.Rounds[1].Base != round1 || !reflect.DeepEqual(loop.Rounds[1].New, []string{"F2"}) {
		t.Fatalf("round 2 = %+v, want N=2 Base=%s New=[F2]", loop.Rounds[1], round1)
	}

	b := next(t, d, 1)
	if b.Next != findings.NextFix || b.Round != 2 || len(b.Items) != 2 || b.Items[0].ID != "F1" || b.Items[1].ID != "F2" {
		t.Fatalf("after round 2 = %+v, want fix round 2 with F1 and F2", b)
	}
	if !strings.Contains(b.Message, "F1 open") || !strings.Contains(b.Message, "F2 open") {
		t.Fatalf("fix message missing findings:\n%s", b.Message)
	}
}

func TestSecondPassFindsNothing(t *testing.T) {
	t.Run("with open finding from round 1", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		round1 := next(t, d, 1).Tree

		if out, code := recordSuite(t, d, ""); code != 1 || out != "no defect witnesses recorded\n" {
			t.Fatalf("empty round 2 exit=%d: %q", code, out)
		}
		assertSecondPassStored(t, true, "", 2)
		loop := storedLoop(t)
		if loop.Rounds[1].N != 2 || loop.Rounds[1].Base != round1 || len(loop.Rounds[1].New) != 0 {
			t.Fatalf("round 2 = %+v", loop.Rounds[1])
		}

		b := next(t, d, 1)
		if b.Next != findings.NextFix || b.Round != 2 || len(b.Items) != 1 || b.Items[0].ID != "F1" {
			t.Fatalf("after empty round 2 = %+v, want fix round 2 with F1", b)
		}
	})
	t.Run("with zero findings from round 1", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestZero(t *testing.T) { if Value() != 0 { t.Fatal(\"no\") } }\n")
		if _, code := recordSuite(t, d, ""); code != 1 {
			t.Fatalf("record exit=%d", code)
		}
		round1 := next(t, d, 1).Tree

		if out, code := recordSuite(t, d, ""); code != 1 || out != "no defect witnesses recorded\n" {
			t.Fatalf("empty round 2 exit=%d: %q", code, out)
		}
		assertSecondPassStored(t, true, "", 2)
		loop := storedLoop(t)
		if loop.Rounds[1].N != 2 || loop.Rounds[1].Base != round1 || len(loop.Rounds[1].New) != 0 {
			t.Fatalf("round 2 = %+v", loop.Rounds[1])
		}

		b := next(t, d, 0)
		wantReason := "converged after 2 rounds: 0 fixed, 0 rejected, 0 wontfix"
		if b.Next != findings.NextDone || b.Round != 2 || b.Reason != wantReason {
			t.Fatalf("after empty round 2 = %+v, want done round 2 (%q)", b, wantReason)
		}
		if !storedLoop(t).Closed {
			t.Fatal("expected loop to be closed")
		}
	})
}

func TestSecondPassOldRegistryWithoutField(t *testing.T) {
	stripSecondPass := func(t *testing.T, extraRounds int) string {
		t.Helper()
		path := registryFile(t)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatal(err)
		}
		loop := raw["loop"].(map[string]any)
		delete(loop, "second_pass")
		if extraRounds > 0 {
			rounds := loop["rounds"].([]any)
			base := rounds[0].(map[string]any)
			for i := 2; i < 2+extraRounds; i++ {
				cp := map[string]any{}
				for k, v := range base {
					cp[k] = v
				}
				cp["n"] = i
				cp["new"] = []any{}
				rounds = append(rounds, cp)
			}
			loop["rounds"] = rounds
		}
		encoded, err := json.MarshalIndent(raw, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("feature off leaves field absent", func(t *testing.T) {
		d := repo(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		stripSecondPass(t, 0)

		a := next(t, d, 1)
		if a.Next != findings.NextFix || a.Round != 1 {
			t.Fatalf("answer = %+v, want fix round 1", a)
		}
		assertNoSecondPassKey(t)
	})
	t.Run("feature on with 1 round triggers second pass", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		head := command(t, d, "git", "rev-parse", "HEAD")
		stripSecondPass(t, 0)

		a := next(t, d, 1)
		if a.Next != findings.NextTSP || a.Round != 2 || !strings.Contains(a.Message, "example.invalid/sample.TestPromise") {
			t.Fatalf("answer = %+v, want tsp round 2", a)
		}
		assertSecondPassStored(t, true, head, 1)
	})
	t.Run("feature on with 2 rounds skips second pass", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		stripSecondPass(t, 1)

		a := next(t, d, 1)
		if a.Next != findings.NextFix || a.Round != 2 {
			t.Fatalf("answer = %+v, want fix round 2", a)
		}
		assertNoSecondPassKey(t)
	})
}

func TestSecondPassStaysOwedAfterTestOnlyCommitsUntilRecorded(t *testing.T) {
	t.Run("open findings stay owed across multiple test-only commits and record preserves base", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "other.go", "package sample\nfunc Other() int { return 0 }\n")
		put(t, d, "value_test.go", redTest)
		commitPending(t, d)
		record(t, d)

		first := next(t, d, 1)
		round1 := first.Tree
		if first.Next != findings.NextTSP || first.Round != 2 {
			t.Fatalf("first = %+v, want tsp round 2", first)
		}

		put(t, d, "other_test.go", "package sample\nimport \"testing\"\n// Keeps the other promise.\nfunc TestOther(t *testing.T) { if Other() != 2 { t.Fatal(\"other broken\") } }\n")
		commitPending(t, d)
		second := next(t, d, 1)
		if second.Next != findings.NextTSP || second.Round != 2 || second.Message != first.Message || second.Reason != first.Reason {
			t.Fatalf("after test commit 1 = %+v, want same tsp round 2\nfirst=%+v", second, first)
		}
		assertSecondPassStored(t, true, round1, 1)

		put(t, d, "extra_test.go", "package sample\nimport \"testing\"\nfunc TestZeroExtra(t *testing.T) { if Other() != 0 { t.Fatal(\"no\") } }\n")
		commitPending(t, d)
		third := next(t, d, 1)
		if third.Next != findings.NextTSP || third.Round != 2 || third.Message != first.Message || third.Reason != first.Reason {
			t.Fatalf("after test commit 2 = %+v, want same tsp round 2\nfirst=%+v", third, first)
		}
		assertSecondPassStored(t, true, round1, 1)

		out, code := recordSuite(t, d, "")
		if code != 0 || out != "F2 recorded other_test.go example.invalid/sample.TestOther\n" {
			t.Fatalf("record round 2 exit=%d: %q", code, out)
		}
		assertSecondPassStored(t, true, "", 2)
		if got := storedLoop(t).Rounds[1]; got.Base != round1 || !reflect.DeepEqual(got.New, []string{"F2"}) {
			t.Fatalf("round 2 = %+v, want Base=%s New=[F2]", got, round1)
		}
		after := next(t, d, 1)
		if after.Next != findings.NextFix || after.Round != 2 || len(after.Items) != 2 {
			t.Fatalf("after record = %+v, want fix round 2 with F1 and F2", after)
		}
	})

	t.Run("zero findings stay owed across a test-only commit and record preserves base", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestZero(t *testing.T) { if Value() != 0 { t.Fatal(\"no\") } }\n")
		if _, code := recordSuite(t, d, ""); code != 1 {
			t.Fatalf("record exit=%d", code)
		}
		first := next(t, d, 1)
		round1 := first.Tree
		if first.Next != findings.NextTSP || first.Round != 2 {
			t.Fatalf("first = %+v, want tsp round 2", first)
		}

		// Commit a new failing test without recording: must NOT close as done or flip to fix.
		put(t, d, "missed_test.go", redTest)
		commitPending(t, d)
		second := next(t, d, 1)
		if second.Next != findings.NextTSP || second.Round != 2 || second.Message != first.Message {
			t.Fatalf("after test commit = %+v, want same tsp round 2", second)
		}
		assertSecondPassStored(t, true, round1, 1)

		out, code := recordSuite(t, d, "")
		if code != 0 || out != "F1 recorded missed_test.go example.invalid/sample.TestPromise\n" {
			t.Fatalf("record round 2 exit=%d: %q", code, out)
		}
		assertSecondPassStored(t, true, "", 2)
		if got := storedLoop(t).Rounds[1]; got.Base != round1 || !reflect.DeepEqual(got.New, []string{"F1"}) {
			t.Fatalf("round 2 = %+v, want Base=%s New=[F1]", got, round1)
		}
		after := next(t, d, 1)
		if after.Next != findings.NextFix || after.Round != 2 || len(after.Items) != 1 || after.Items[0].ID != "F1" {
			t.Fatalf("after record = %+v, want fix round 2 with F1", after)
		}
	})

	t.Run("stops being owed when production source changes after being asked", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		if a := next(t, d, 1); a.Next != findings.NextTSP || a.Round != 2 {
			t.Fatalf("first = %+v, want tsp round 2", a)
		}
		put(t, d, "value.go", fixedValue)
		commitPending(t, d)
		after := next(t, d, 1)
		if after.Next != findings.NextTSP || after.Round != 2 || after.Scope == nil || !reflect.DeepEqual(after.Scope.Paths, []string{"value.go"}) {
			t.Fatalf("after source change = %+v, want focused tsp round 2 on value.go", after)
		}
	})

	t.Run("stops being owed when disabled after being asked", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		if a := next(t, d, 1); a.Next != findings.NextTSP || a.Round != 2 {
			t.Fatalf("first = %+v, want tsp round 2", a)
		}
		if _, err := feature.Set(secondPassFeatureID, false); err != nil {
			t.Fatalf("disable %s: %v", secondPassFeatureID, err)
		}
		after := next(t, d, 1)
		if after.Next != findings.NextFix || after.Round != 1 || len(after.Items) != 1 || after.Items[0].ID != "F1" {
			t.Fatalf("after disable = %+v, want fix round 1 with F1", after)
		}
		assertSecondPassStored(t, true, "", 1)
	})
}

func TestSecondPassSettlesOwedRejectedRemovalBeforeAsking(t *testing.T) {
	t.Run("only rejected finding still present settles removal first then asks second pass", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "value_test.go", redTest)
		record(t, d)
		if out, code := findings.SetVerdict(d, "F1", "rejected", "not promised"); code != 0 {
			t.Fatalf("verdict exit=%d: %q", code, out)
		}

		first := next(t, d, 1)
		if first.Next != findings.NextFix || first.Round != 1 || len(first.Items) != 1 || first.Items[0].Status != "rejected" {
			t.Fatalf("with rejected test still present = %+v, want fix round 1 with rejected item", first)
		}
		assertNoSecondPassKey(t)

		command(t, d, "git", "rm", "-q", "value_test.go")
		second := next(t, d, 1)
		if second.Next != findings.NextTSP || second.Round != 2 || second.Scope != nil {
			t.Fatalf("after removal = %+v, want tsp round 2 second pass", second)
		}
		if !strings.Contains(second.Message, "no test failing on the unmodified code") {
			t.Fatalf("message = %q, want zero-witness message after removal", second.Message)
		}
		assertSecondPassStored(t, true, second.Tree, 1)
	})

	t.Run("one rejected and one open finding asks second pass listing only the open one", func(t *testing.T) {
		d := repo(t)
		enableSecondPass(t)
		put(t, d, "other.go", "package sample\nfunc Other() int { return 0 }\n")
		commitPending(t, d)
		put(t, d, "value_test.go", redTest)
		put(t, d, "other_test.go", "package sample\nimport \"testing\"\n// Keeps other promise.\nfunc TestOther(t *testing.T) { if Other() != 2 { t.Fatal(\"other\") } }\n")
		commitPending(t, d)
		if _, code := recordSuite(t, d, ""); code != 0 {
			t.Fatalf("record exit=%d", code)
		}
		// Reject whichever finding is TestPromise.
		var rejectID, openTest, rejectedTest string
		for _, f := range storedFindings(t) {
			if strings.Contains(f.Test, "TestPromise") {
				rejectID, rejectedTest = f.ID, f.Test
			} else {
				openTest = f.Test
			}
		}
		if out, code := findings.SetVerdict(d, rejectID, "rejected", "not promised"); code != 0 {
			t.Fatalf("verdict exit=%d: %q", code, out)
		}

		a := next(t, d, 1)
		if a.Next != findings.NextTSP || a.Round != 2 || a.Scope != nil {
			t.Fatalf("answer = %+v, want tsp round 2", a)
		}
		if !strings.Contains(a.Message, openTest) || strings.Contains(a.Message, rejectedTest) {
			t.Fatalf("message should list only %s (not %s):\n%s", openTest, rejectedTest, a.Message)
		}
	})
}

func TestSecondPassListsOpenWitnessFromEarlierLoop(t *testing.T) {
	d := repo(t)
	put(t, d, "other.go", "package sample\nfunc Other() int { return 0 }\n")
	put(t, d, "value_test.go", redTest)
	commitPending(t, d)
	record(t, d)
	// Stop loop 1 via no progress while F1 stays open.
	if a := next(t, d, 1); a.Next != findings.NextFix {
		t.Fatalf("loop 1 fix 1 = %+v", a)
	}
	put(t, d, "unrelated.go", "package sample\nfunc U() int { return 1 }\n")
	if a := next(t, d, 1); a.Next != findings.NextFix {
		t.Fatalf("loop 1 fix 2 = %+v", a)
	}
	put(t, d, "unrelated.go", "package sample\nfunc U() int { return 2 }\n")
	if a := next(t, d, 3); a.Next != findings.NextStop {
		t.Fatalf("loop 1 stop = %+v", a)
	}

	// Start loop 2 with second-pass enabled and a new witness F2.
	enableSecondPass(t)
	put(t, d, "other_test.go", "package sample\nimport \"testing\"\n// Keeps other promise.\nfunc TestOther(t *testing.T) { if Other() != 2 { t.Fatal(\"other\") } }\n")
	commitPending(t, d)
	out, code := recordSuite(t, d, "")
	if code != 0 || !strings.Contains(out, "F2 recorded") {
		t.Fatalf("loop 2 record exit=%d: %q", code, out)
	}

	a := next(t, d, 1)
	if a.Next != findings.NextTSP || a.Round != 2 {
		t.Fatalf("loop 2 second pass = %+v, want tsp round 2", a)
	}
	for _, want := range []string{"example.invalid/sample.TestPromise", "example.invalid/sample.TestOther"} {
		if !strings.Contains(a.Message, want) {
			t.Fatalf("message missing %q:\n%s", want, a.Message)
		}
	}
}

func TestSecondPassRunsOncePerLoopIncludingAfterDone(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	// Loop 1: second pass (empty) -> fix -> focused round (empty) -> done.
	if a := next(t, d, 1); a.Next != findings.NextTSP || a.Round != 2 || a.Scope != nil {
		t.Fatalf("loop 1 second pass = %+v", a)
	}
	if _, code := recordSuite(t, d, ""); code != 1 {
		t.Fatalf("loop 1 round 2 record exit=%d", code)
	}
	if a := next(t, d, 1); a.Next != findings.NextFix || a.Round != 2 {
		t.Fatalf("loop 1 fix = %+v", a)
	}
	put(t, d, "value.go", fixedValue)
	commitPending(t, d)
	if a := next(t, d, 1); a.Next != findings.NextTSP || a.Round != 3 || a.Scope == nil {
		t.Fatalf("loop 1 focused round = %+v", a)
	}
	if _, code := recordSuite(t, d, ""); code != 1 {
		t.Fatalf("loop 1 round 3 record exit=%d", code)
	}
	if a := next(t, d, 0); a.Next != findings.NextDone {
		t.Fatalf("loop 1 done = %+v", a)
	}

	// Loop 2 on the same branch gets its own single second pass.
	put(t, d, "other.go", "package sample\nfunc Other() int { return 0 }\n")
	commitPending(t, d)
	put(t, d, "other_test.go", "package sample\nimport \"testing\"\n// Keeps other promise.\nfunc TestOther(t *testing.T) { if Other() != 2 { t.Fatal(\"other\") } }\n")
	commitPending(t, d)
	if out, code := recordSuite(t, d, ""); code != 0 || !strings.Contains(out, "F2 recorded") {
		t.Fatalf("loop 2 record exit=%d: %q", code, out)
	}
	second := next(t, d, 1)
	if second.Next != findings.NextTSP || second.Round != 2 || second.Scope != nil {
		t.Fatalf("loop 2 second pass = %+v, want tsp round 2", second)
	}
	if !strings.Contains(second.Message, "example.invalid/sample.TestOther") || strings.Contains(second.Message, "example.invalid/sample.TestPromise") {
		t.Fatalf("loop 2 message should list only TestOther:\n%s", second.Message)
	}
	assertSecondPassStored(t, true, second.Tree, 1)

	if _, code := recordSuite(t, d, ""); code != 1 {
		t.Fatalf("loop 2 round 2 record exit=%d", code)
	}
	after := next(t, d, 1)
	if after.Next != findings.NextFix || after.Round != 2 || len(after.Items) != 1 || after.Items[0].ID != "F2" {
		t.Fatalf("loop 2 after round 2 = %+v, want fix round 2 with F2 only", after)
	}
}

func TestSecondPassRefreshesPendingBaseAfterRevertedFix(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)

	// Fix value.go in C2: second-pass is skipped (source changed), focused round 2 sets Pending = C2.
	put(t, d, "value.go", fixedValue)
	commitPending(t, d)
	focused := next(t, d, 1)
	if focused.Next != findings.NextTSP || focused.Round != 2 || focused.Scope == nil {
		t.Fatalf("focused round = %+v, want focused tsp round 2", focused)
	}

	// Revert value.go in C3 back to round 1's source (Value() == 0).
	put(t, d, "value.go", "package sample\nfunc Value() int { return 0 }\n")
	commitPending(t, d)
	reverted := command(t, d, "git", "rev-parse", "HEAD")

	sp := next(t, d, 1)
	if sp.Next != findings.NextTSP || sp.Round != 2 || sp.Scope != nil || sp.Tree != reverted {
		t.Fatalf("second pass = %+v, want tsp round 2 with nil scope at %s", sp, reverted)
	}
	gotPending := storedLoop(t).Pending
	put(t, d, "second_test.go", "package sample\nimport \"testing\"\n// Keeps the second promise.\nfunc TestSecond(t *testing.T) { if Value() != 1 { t.Fatal(\"still broken on C3\") } }\n")
	commitPending(t, d)
	out, code := recordSuite(t, d, "")
	if gotPending != reverted || code != 0 || !strings.Contains(out, "F2 recorded") {
		t.Fatalf("pending = %s (want reverted HEAD %s); record round 2 exit=%d: %q", gotPending, reverted, code, out)
	}
}

func TestSecondPassSettlesRejectedRemovalIfRejectedAfterAsked(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)

	first := next(t, d, 1)
	if first.Next != findings.NextTSP || first.Round != 2 || !strings.Contains(first.Message, "TestPromise") {
		t.Fatalf("first = %+v", first)
	}
	round1 := first.Tree

	if out, code := findings.SetVerdict(d, "F1", "rejected", "not promised"); code != 0 {
		t.Fatalf("verdict exit=%d: %q", code, out)
	}
	second := next(t, d, 1)
	if second.Next != findings.NextFix || second.Round != 1 || len(second.Items) != 1 || second.Items[0].Status != "rejected" {
		t.Fatalf("after F1 rejected (test still on disk), want fix round 1 with rejected item, got %+v", second)
	}
	if got := storedLoop(t).Pending; got != round1 {
		t.Fatalf("pending = %q, want %q kept so second pass runs after rejected test removal", got, round1)
	}

	command(t, d, "git", "rm", "-q", "value_test.go")
	third := next(t, d, 1)
	if third.Next != findings.NextTSP || third.Round != 2 || third.Scope != nil {
		t.Fatalf("after removal, want tsp round 2, got %+v", third)
	}
}

func TestSecondPassSettlesBrokenSuiteBeforeAsking(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "a/a.go", "package a\nfunc A() int { return 0 }\n")
	put(t, d, "a/a_test.go", "package a\nimport \"testing\"\nfunc TestA(t *testing.T) {}\n")
	commitPending(t, d)
	if out, code := recordSuite(t, d, "go test -count=1 ./a"); code != 1 {
		t.Fatalf("record ./a exit=%d: %q", code, out)
	}
	put(t, d, "value_test.go", redTest)
	commitPending(t, d)
	if out, code := recordSuite(t, d, "go test -count=1 ."); code != 0 {
		t.Fatalf("record root exit=%d: %q", code, out)
	}
	// Break the second suite in a test-only commit so it fails to build (Status: "suite").
	put(t, d, "a/a_test.go", "package a\nnot valid go {{{\n")
	commitPending(t, d)

	a := next(t, d, 1)
	if a.Next != findings.NextFix {
		t.Fatalf("with a broken recorded suite alongside F1, got %s instead of fix to settle suite first: %+v", a.Next, a)
	}
}

func TestSecondPassDoesNotClaimNoFailingTestWhenWontfixRemainsFailing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		askFirst bool
	}{
		{name: "wontfix before first next", askFirst: false},
		{name: "wontfix after second pass asked", askFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := repo(t)
			enableSecondPass(t)
			put(t, d, "value_test.go", redTest)
			record(t, d)
			if tc.askFirst {
				if a := next(t, d, 1); a.Next != findings.NextTSP || a.Round != 2 {
					t.Fatalf("first = %+v", a)
				}
			}
			if out, code := findings.SetVerdict(d, "F1", "wontfix", "accepted"); code != 0 {
				t.Fatalf("verdict exit=%d: %q", code, out)
			}
			a := next(t, d, 1)
			if a.Next != findings.NextTSP || a.Round != 2 {
				t.Fatalf("answer = %+v, want tsp round 2", a)
			}
			if strings.Contains(a.Message, "no test failing on the unmodified code") {
				t.Fatalf("contradictory message claims no test failing while wontfix note reports it failing:\n%s", a.Message)
			}
			for _, want := range []string{"Keep those tests as they are", "Finding no new defect is a valid result.", "kept failing by the user's wontfix:"} {
				if !strings.Contains(a.Message, want) {
					t.Fatalf("message missing %q:\n%s", want, a.Message)
				}
			}
		})
	}
}
