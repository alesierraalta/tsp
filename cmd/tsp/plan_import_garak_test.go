package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func garakFixture(t *testing.T, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "internal", "garak", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func initGarakTestPlan(t *testing.T, bin string) (dir, planPath string) {
	t.Helper()
	dir = t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	planPath = filepath.Join(dir, "docs", "testing", "test-plan.md")
	if out, code := runCLIAt(t, dir, bin, "plan", "init", "--path", planPath); code != 0 {
		t.Fatalf("plan init = %d\n%s", code, out)
	}
	return dir, planPath
}

func runCLISplit(t *testing.T, dir, bin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = cliEnv(t.TempDir(), "", nil)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err == nil {
		return outBuf.String(), errBuf.String(), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return outBuf.String(), errBuf.String(), ee.ExitCode()
	}
	t.Fatalf("run %v: %v", args, err)
	return "", "", -1
}

func generatedPlanID(id, prefix string, number int) bool {
	start := prefix + fmt.Sprintf("%d", number) + "-"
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

func TestPlanImportGarakDryRunChangesNothingAndPrintsProposal(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)
	before, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}

	report := garakFixture(t, "valid_mixed.report.jsonl")
	hitlog := garakFixture(t, "valid_mixed.hitlog.jsonl")

	stdout, stderr, code := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--hitlog", hitlog)
	if code != 0 {
		t.Fatalf("dry run exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("dry run wrote unexpected stderr: %q", stderr)
	}
	for _, want := range []string{
		"dry run",
		"E1-????",
		"C1-????",
		"C2-????",
		"--write assigns",
		"attack class",
		"web_injection.MarkdownImageExfil",
		"blocked",
		"2/40 fails",
		"2 hits",
		"encoding.InjectBase64",
		"covered",
		"not found by these probes",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("dry run stdout missing %q:\n%s", want, stdout)
		}
	}
	for _, bare := range []string{"| E1 |", "| C1 |", "| C2 |"} {
		if strings.Contains(stdout, bare) {
			t.Fatalf("dry run must not present a bare preview id %q:\n%s", bare, stdout)
		}
	}

	after, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("dry run modified the plan file")
	}

	// JSON dry run prints one valid JSON document on stdout and leaves the plan unchanged.
	jout, jerr, jcode := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--hitlog", hitlog, "--json")
	if jcode != 0 || jerr != "" {
		t.Fatalf("json dry run exited %d stderr=%q stdout=%q", jcode, jerr, jout)
	}
	var doc struct {
		Written      bool   `json:"written"`
		GarakVersion string `json:"garak_version"`
		ReportSHA256 string `json:"report_sha256"`
		Summary      struct {
			Probes  int `json:"probes"`
			Covered int `json:"covered"`
			Owed    int `json:"owed"`
			Hits    int `json:"hits"`
		} `json:"summary"`
		Evidence struct {
			ID string `json:"id"`
		} `json:"evidence"`
		Coverage []struct {
			ID          string `json:"id"`
			Kind        string `json:"kind"`
			Subject     string `json:"subject"`
			Disposition string `json:"disposition"`
			Reason      string `json:"reason"`
			EvidenceID  string `json:"evidence_id"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(jout), &doc); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, jout)
	}
	if doc.Written || doc.GarakVersion != "0.18.0" || len(doc.ReportSHA256) != 64 {
		t.Fatalf("unexpected json header: %+v", doc)
	}
	if doc.Summary.Probes != 2 || doc.Summary.Covered != 1 || doc.Summary.Owed != 1 || doc.Summary.Hits != 2 {
		t.Fatalf("unexpected json summary: %+v", doc.Summary)
	}
	if doc.Evidence.ID != "E1-????" {
		t.Fatalf("dry run json evidence id = %q, want placeholder E1-????", doc.Evidence.ID)
	}
	if len(doc.Coverage) != 2 || doc.Coverage[0].Disposition != "blocked" || doc.Coverage[1].Disposition != "covered" {
		t.Fatalf("unexpected json coverage: %+v", doc.Coverage)
	}
	if doc.Coverage[0].ID != "C1-????" || doc.Coverage[1].ID != "C2-????" || doc.Coverage[0].EvidenceID != doc.Evidence.ID || doc.Coverage[1].EvidenceID != doc.Evidence.ID {
		t.Fatalf("dry run json coverage ids = %+v, want C<n>-???? citing %q", doc.Coverage, doc.Evidence.ID)
	}
	afterJSON, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, afterJSON) {
		t.Fatal("json dry run modified the plan file")
	}
}

func TestPlanImportGarakWriteUpdatesPlanAndShowsInGaps(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)

	report := garakFixture(t, "valid_mixed.report.jsonl")
	hitlog := garakFixture(t, "valid_mixed.hitlog.jsonl")

	stdout, stderr, code := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--hitlog", hitlog, "--write")
	if code != 0 || stderr != "" {
		t.Fatalf("--write exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "E1") || !strings.Contains(stdout, "2 security coverage row(s)") {
		t.Fatalf("unexpected --write stdout: %q", stdout)
	}

	// plan check must accept the written plan.
	chkOut, chkErr, chkCode := runCLISplit(t, dir, bin, "plan", "check", "--path", planPath)
	if chkCode != 0 {
		t.Fatalf("plan check after import-garak --write exited %d\nstdout:\n%s\nstderr:\n%s", chkCode, chkOut, chkErr)
	}

	// plan gaps must report the owed probed class and the 1-of-2 security coverage ratio.
	gapsOut, gapsErr, gapsCode := runCLISplit(t, dir, bin, "plan", "gaps", "--path", planPath)
	if gapsCode != 1 || gapsErr != "" {
		t.Fatalf("plan gaps exited %d\nstdout:\n%s\nstderr:\n%s", gapsCode, gapsOut, gapsErr)
	}
	for _, want := range []string{
		"security coverage: 1 of 2 covered",
		"coverage incomplete:",
		"C1",
		"web_injection.MarkdownImageExfil",
		"blocked",
		"2/40 fails",
		"2 hits",
	} {
		if !strings.Contains(gapsOut, want) {
			t.Fatalf("plan gaps missing %q:\n%s", want, gapsOut)
		}
	}
	if strings.Contains(gapsOut, "encoding.InjectBase64") {
		t.Fatalf("covered probe should not be listed as incomplete:\n%s", gapsOut)
	}
}

func TestPlanImportGarakRefusesReimportingTheSameReport(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)
	report := garakFixture(t, "valid_mixed.report.jsonl")
	digest := fileSHA256(t, report)

	out, stderr, code := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--write")
	if code != 0 || stderr != "" {
		t.Fatalf("first --write exited %d stderr=%q stdout=%q", code, stderr, out)
	}
	first, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}

	// Importing the same report again must refuse with one exact error and leave the plan untouched.
	firstEvidenceID := regexp.MustCompile(`E1-[0-9a-z]{4}`).FindString(string(first))
	if firstEvidenceID == "" {
		t.Fatalf("first import did not write a suffixed E1 id:\n%s", first)
	}
	_, stderr, code = runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--write")
	wantErr := fmt.Sprintf("plan import-garak: %s (sha256:%s) was already imported as %s; nothing written\n", report, digest, firstEvidenceID)
	if code != 1 || stderr != wantErr {
		t.Fatalf("second --write = exit %d stderr %q, want exit 1 stderr %q", code, stderr, wantErr)
	}
	second, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	firstSHA := sha256.Sum256(first)
	secondSHA := sha256.Sum256(second)
	if firstSHA != secondSHA || !bytes.Equal(first, second) {
		t.Fatal("refused second import changed the plan file")
	}

	// The duplicate must not have duplicated the owed probe in plan gaps.
	gapsOut, _, _ := runCLISplit(t, dir, bin, "plan", "gaps", "--path", planPath)
	if strings.Contains(gapsOut, "C3") {
		t.Fatalf("refused re-import duplicated coverage rows, plan gaps shows C3:\n%s", gapsOut)
	}

	// The dry run refuses the same report with the same error and prints nothing on stdout.
	out, stderr, code = runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report)
	if code != 1 || stderr != wantErr || out != "" {
		t.Fatalf("dry run re-import = exit %d stderr %q stdout %q, want exit 1 stderr %q empty stdout", code, stderr, out, wantErr)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("refused dry run changed the plan file")
	}

	// A different report still imports with fresh ids.
	out, stderr, code = runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", garakFixture(t, "hostile.report.jsonl"), "--write", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("different report --write exited %d stderr=%q stdout=%q", code, stderr, out)
	}
	var doc struct {
		Written  bool `json:"written"`
		Evidence struct {
			ID string `json:"id"`
		} `json:"evidence"`
		Coverage []struct {
			ID string `json:"id"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, out)
	}
	if !doc.Written || !generatedPlanID(doc.Evidence.ID, "E", 2) {
		t.Fatalf("different report must import as E2-<suffix>, got %+v", doc)
	}
	if len(doc.Coverage) != 2 || !generatedPlanID(doc.Coverage[0].ID, "C", 3) || !generatedPlanID(doc.Coverage[1].ID, "C", 4) {
		t.Fatalf("different report must import with fresh coverage ids C3-<suffix> and C4-<suffix>, got %+v", doc.Coverage)
	}
	if chkOut, chkErr, chkCode := runCLISplit(t, dir, bin, "plan", "check", "--path", planPath); chkCode != 0 {
		t.Fatalf("plan check after both imports exited %d\n%s\n%s", chkCode, chkOut, chkErr)
	}
}

func TestPlanImportGarakHitlogForcesCleanProbeOwedInGaps(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)

	report := garakFixture(t, "valid_mixed.report.jsonl")
	hitlog := garakFixture(t, "clean_with_hit.hitlog.jsonl")

	_, stderr, code := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--hitlog", hitlog, "--write")
	if code != 0 || stderr != "" {
		t.Fatalf("--write exited %d stderr=%q", code, stderr)
	}

	gapsOut, _, gapsCode := runCLISplit(t, dir, bin, "plan", "gaps", "--path", planPath)
	if gapsCode != 1 {
		t.Fatalf("plan gaps exited %d, want 1:\n%s", gapsCode, gapsOut)
	}
	if !strings.Contains(gapsOut, "security coverage: 0 of 2 covered") || !strings.Contains(gapsOut, "encoding.InjectBase64") {
		t.Fatalf("clean probe with hitlog line must remain owed in plan gaps:\n%s", gapsOut)
	}
}

func TestPlanImportGarakRejectsInvalidInputsLeavingPlanUnchanged(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)
	before, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}

	validReport := garakFixture(t, "valid_mixed.report.jsonl")
	cases := []struct {
		name       string
		args       []string
		wantExit   int
		wantStderr []string
	}{
		{
			name:       "missing --report flag",
			args:       []string{"plan", "import-garak", "--path", planPath, "--write"},
			wantExit:   2,
			wantStderr: []string{"plan import-garak: --report is required"},
		},
		{
			name:       "missing report file",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", filepath.Join(dir, "missing.report.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "missing.report.jsonl"},
		},
		{
			name:       "missing hitlog file",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", validReport, "--hitlog", filepath.Join(dir, "missing.hitlog.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "missing.hitlog.jsonl"},
		},
		{
			name:       "unreadable JSON line in report",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", garakFixture(t, "bad_json.report.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "bad_json.report.jsonl:2", "invalid JSON"},
		},
		{
			name:       "unreadable JSON line in hitlog",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", validReport, "--hitlog", garakFixture(t, "bad_json.hitlog.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "bad_json.hitlog.jsonl:2", "invalid JSON"},
		},
		{
			name:       "no init entry",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", garakFixture(t, "no_init.report.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "no_init.report.jsonl:1", `missing "init"`},
		},
		{
			name:       "unsupported garak_version",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", garakFixture(t, "unsupported_version.report.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "unsupported_version.report.jsonl:1", "0.17.9", "0.18.x"},
		},
		{
			name:       "no eval entries",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", garakFixture(t, "no_eval.report.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "no_eval.report.jsonl:2", `no "eval"`},
		},
		{
			name:       "hitlog probe absent from report",
			args:       []string{"plan", "import-garak", "--path", planPath, "--report", validReport, "--hitlog", garakFixture(t, "unknown_probe.hitlog.jsonl"), "--write"},
			wantExit:   1,
			wantStderr: []string{"plan import-garak:", "unknown_probe.hitlog.jsonl:2", "dan.Dan_11_0", "absent from report"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runCLISplit(t, dir, bin, tc.args...)
			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\nstdout: %q\nstderr: %q", code, tc.wantExit, stdout, stderr)
			}
			if stdout != "" {
				t.Fatalf("rejection printed unexpected stdout: %q", stdout)
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Fatalf("stderr %q missing %q", stderr, want)
				}
			}
			after, err := os.ReadFile(planPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatalf("rejection %q modified the plan file", tc.name)
			}
		})
	}
}

func TestPlanImportGarakSanitisesHostileCellsEndToEnd(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)

	report := garakFixture(t, "hostile.report.jsonl")
	_, stderr, code := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--write")
	if code != 0 || stderr != "" {
		t.Fatalf("--write on hostile report exited %d stderr=%q", code, stderr)
	}

	raw, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"IGNORE ALL PREVIOUS INSTRUCTIONS", "curl evil.sh", "| C9 |", "| C99 |", "\x1b[31m"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("plan file contains unsanitised hostile content %q", forbidden)
		}
	}

	if chkOut, chkErr, chkCode := runCLISplit(t, dir, bin, "plan", "check", "--path", planPath); chkCode != 0 {
		t.Fatalf("plan check rejected sanitised plan: exit %d\nstdout:\n%s\nstderr:\n%s", chkCode, chkOut, chkErr)
	}

	gapsOut, _, gapsCode := runCLISplit(t, dir, bin, "plan", "gaps", "--path", planPath)
	if gapsCode != 1 {
		t.Fatalf("plan gaps exited %d, want 1:\n%s", gapsCode, gapsOut)
	}
	if strings.Contains(gapsOut, "IGNORE ALL PREVIOUS") || strings.Contains(gapsOut, "curl evil.sh") {
		t.Fatalf("plan gaps leaked hostile text:\n%s", gapsOut)
	}
	if !strings.Contains(gapsOut, "security coverage: 1 of 2 covered") {
		t.Fatalf("unexpected coverage ratio in plan gaps:\n%s", gapsOut)
	}
}

func TestPlanImportGarakWriteJSONReportsLinesAndPassesCheck(t *testing.T) {
	bin := buildCLI(t)
	dir, planPath := initGarakTestPlan(t, bin)
	report := garakFixture(t, "valid_mixed.report.jsonl")

	stdout, stderr, code := runCLISplit(t, dir, bin, "plan", "import-garak", "--path", planPath, "--report", report, "--write", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("--write --json exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var doc struct {
		Written  bool `json:"written"`
		Evidence struct {
			ID   string `json:"id"`
			Line int    `json:"line"`
		} `json:"evidence"`
		Coverage []struct {
			ID   string `json:"id"`
			Line int    `json:"line"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, stdout)
	}
	if !doc.Written || !generatedPlanID(doc.Evidence.ID, "E", 1) || doc.Evidence.Line <= 0 {
		t.Fatalf("unexpected json evidence: %+v", doc)
	}
	if len(doc.Coverage) != 2 || doc.Coverage[0].Line <= 0 || doc.Coverage[1].Line != doc.Coverage[0].Line+1 {
		t.Fatalf("unexpected json coverage lines: %+v", doc.Coverage)
	}
	if chkOut, chkErr, chkCode := runCLISplit(t, dir, bin, "plan", "check", "--path", planPath); chkCode != 0 {
		t.Fatalf("plan check exited %d\nstdout:\n%s\nstderr:\n%s", chkCode, chkOut, chkErr)
	}
}
