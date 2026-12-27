package assets

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/buildinfo"
)

var expected = []string{
	"agent-eval", "appsec-adversarial-auditor", "breakcheck", "ci-speedup", "clean-architecture-audit", "contract-compat-testing", "crash-and-process-testing", "database-persistence-testing",
	"dependency-legitimacy", "docker-test-containers", "exploit-testing", "go-testing", "iac-safe-auditor", "implementation-theater",
	"llm-eval-design", "llm-redteam", "messaging-eventdriven-testing", "no-excess-tests", "python-testing-patterns", "rag-audit-evaluator", "real-run-validation", "resilience-fault-injection", "runtime-reliability-testing", "silent-degradation",
	"test-strategy", "test-strategy-verifier",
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

func TestTestStrategyDescriptionPreservesDiscoveryTriggers(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	description := regexp.MustCompile(`(?m)^description:\s*"?([^"\n]+?)"?\s*$`).FindSubmatch(data)
	if description == nil {
		t.Fatal("test-strategy frontmatter has no single-line description")
	}
	const want = "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
	if got := string(description[1]); got != want {
		t.Fatalf("test-strategy description = %q, want %q", got, want)
	}
}

// A normal TSP request loads this embedded skill, not the runtime pilot README.
// The normal TSP flow rehearses a committed change's integration before calling it ready, and reports each
// combination, so "it passes on my branch" is never the whole answer.
func TestTestStrategyRehearsesTheIntegrationBeforeReporting(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/references/plan-and-audit.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(data), "## 6d. Rehearse the Integration")
	step, _, hasReportHeading := strings.Cut(after, "## 7. Finish by Writing the Plan")
	if !found || !hasReportHeading {
		t.Fatal("the installed test-strategy skill must rehearse the integration before reporting")
	}
	for _, required := range []string{"`tsp rehearse`", "`--prs`", "`--plan`", "`unavailable`", "`merge-conflict`", "`suite-failure`", "`refused-evidence`"} {
		if !strings.Contains(step, required) {
			t.Errorf("the rehearsal step is missing %q", required)
		}
	}
}

func TestTestStrategyRoutesRealRunsBeforeReporting(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/references/plan-and-audit.md")
	if err != nil {
		t.Fatal(err)
	}
	const heading = "## 6c. Run Applicable Journeys Through the Real Interface"
	_, after, found := strings.Cut(string(data), heading)
	step, report, hasReportHeading := strings.Cut(after, "## 7. Finish by Writing the Plan")
	if !found || !hasReportHeading {
		t.Fatal("the installed test-strategy skill must route applicable real runs before reporting")
	}
	report, _, _ = strings.Cut(report, "## 8.")
	if !strings.Contains(report, "each journey step 6c drove or ruled out, with its status") {
		t.Error("the chat report must list each real-interface journey with its status")
	}
	for _, required := range []string{
		"`real-run-validation`", "`Real-run recipes`", "`tsp plan admit`",
		"`passed`", "`failed`", "`unavailable`", "`not applicable`",
	} {
		if !strings.Contains(step, required) {
			t.Errorf("the installed real-run step is missing %q", required)
		}
	}
}

// Issue #705: a locally runnable external dependency (identity provider such as Keycloak, database, queue,
// object store, mail sink, third-party API) never leaves a real-run journey `unavailable` or
// `not-applicable`. The rule is pinned in each of the four documents a run reads, inside the section that owns
// real runs: step 6c, the real-run criteria, the plan's recipes, and the real-run skill's hard rules and gates.
// Issue #711: the disposable-instance rule also requires measuring startup and storage cleanup: record the
// startup time to readiness and `docker system df` before/after, reuse one pinned image, label test containers
// `ephemeral=1`, wait on readiness (never a fixed sleep), and leave no container, volume or image left behind.
func TestTestStrategyRequiresDisposableRealDependencyFixtures(t *testing.T) {
	// section reads path and returns the text between the start and end headings; a missing
	// heading fails with missing.
	section := func(path, start, end, missing string) string {
		data, err := fs.ReadFile(Skills(), path)
		if err != nil {
			t.Fatal(err)
		}
		_, after, found := strings.Cut(string(data), start)
		body, _, hasEnd := strings.Cut(after, end)
		if !found || !hasEnd {
			t.Fatal(missing)
		}
		return body
	}
	check := func(label, body string, phrases []string) {
		for _, required := range phrases {
			if !strings.Contains(body, required) {
				t.Errorf("%s is missing %q", label, required)
			}
		}
	}

	measure := []string{
		"startup time to readiness",
		"`docker system df`",
		"no container, volume or image left behind",
		"one pinned image reused",
		"`ephemeral=1`",
		"never a fixed sleep",
	}
	shared := append([]string{
		"disposable local instance",
		"a missing fixture is a gap to close, not a reason to skip",
		"a mock or fake of the dependency is not a real run",
		"cannot run locally at all",
		"`docker-test-containers`",
	}, measure...)
	for _, s := range []struct{ path, start, end, missing, label string }{
		{
			path:    "test-strategy/references/plan-and-audit.md",
			start:   "## 6c. Run Applicable Journeys Through the Real Interface",
			end:     "## 6d. Rehearse the Integration",
			missing: "plan-and-audit.md must keep step 6c ahead of 6d",
			label:   "step 6c",
		},
		{
			path:    "test-strategy/references/verification-techniques.md",
			start:   "## Real-run validation",
			end:     "## Integration rehearsal",
			missing: "verification-techniques.md must keep Real-run validation ahead of Integration rehearsal",
			label:   "the real-run criteria",
		},
		{
			path:    "test-strategy/assets/test-plan-template.md",
			start:   "## Real-run recipes",
			end:     "## Layer matrix",
			missing: "the plan template must keep Real-run recipes ahead of the Layer matrix",
			label:   "the Real-run recipes section",
		},
	} {
		check(s.label, section(s.path, s.start, s.end, s.missing), shared)
	}

	skill, err := fs.ReadFile(Skills(), "real-run-validation/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	check("real-run-validation/SKILL.md", string(skill), append([]string{
		"External service (IdP, DB, queue, object storage, mail, third-party API)",
		"disposable local instance",
		"a missing fixture is a gap to close, not a reason to report the journey unverified",
		"a mock or fake of the dependency is not a real run",
		"cannot run locally at all",
		"`docker-test-containers`",
	}, measure...))
}

// The legacy bridge requirement remains pinned independently of the TSP build version.
func TestSkillNamesTheTppVersionItRequires(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	field := regexp.MustCompile(`(?m)^\s*requires_tpp:\s*"?([0-9]+\.[0-9]+\.[0-9]+)"?\s*$`).FindSubmatch(data)
	if field == nil {
		t.Fatal("test-strategy frontmatter has no requires_tpp")
	}
	if got := string(field[1]); got != "0.5.1" {
		t.Fatalf("test-strategy requires tpp %s, want legacy bridge version 0.5.1", got)
	}
	// The lean skill never runs tsp itself, so it names no install path: the requirement lives in the
	// frontmatter, where doctor and sync read it.
}

// The canonical requirement is the TSP release this skill ships with, installed from the new module.
func TestSkillRequiresTheTspReleaseItShipsWith(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	field := regexp.MustCompile(`(?m)^\s*requires_tsp:\s*"?([0-9]+\.[0-9]+\.[0-9]+)"?\s*$`).FindSubmatch(data)
	if field == nil {
		t.Fatal("test-strategy frontmatter has no requires_tsp")
	}
	if got := string(field[1]); got != buildinfo.Version {
		t.Fatalf("test-strategy requires tsp %s, want the shipped build %s", got, buildinfo.Version)
	}
	if got := string(requiredVersion(data)[1]); got != buildinfo.Version {
		t.Fatalf("required version = %s, want requires_tsp to win over legacy keys", got)
	}
}

// requiredVersion reads the binary version a skill's frontmatter requires: requires_tpp, or requires_tpp
// in a skill written before the rename.
func requiredVersion(skill []byte) [][]byte {
	for _, key := range []string{"requires_tsp", "requires_tpp", "requires_rdd_plus"} {
		if m := regexp.MustCompile(`(?m)^\s*` + key + `:\s*"?([0-9]+\.[0-9]+\.[0-9]+)"?\s*$`).FindSubmatch(skill); m != nil {
			return m
		}
	}
	return nil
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

// The test gap in the gpt-6-luna readings was runs that reported defects and wrote no test file at all. The
// lean skill has no plan to close on: its deliverable is the test itself, one per defect, red on today's code
// and green once fixed, in the repository's own test files. This pins that deliverable.
func TestTestStrategySkillRequiresATestFileForEveryReportedFinding(t *testing.T) {
	skillData, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	auditData, err := fs.ReadFile(Skills(), "test-strategy/references/plan-and-audit.md")
	if err != nil {
		t.Fatalf("references/plan-and-audit.md missing: %v", err)
	}
	text := string(skillData) + "\n" + string(auditData)
	for _, want := range []struct{ phrase, contract string }{
		{"leave one test per defect in the", "the deliverable: a test in the suite for every defect"},
		{"RED on today's code", "the test has to fail on the defective code"},
		{"GREEN once the defect is fixed", "and pass once it is fixed, so it pins the defect and not today's output"},
		{"Pin every defect** in the repository's own test files", "where the tests go: the suite, not a scratch file"},
		{"the candidate fix in the source", "the fix is written in the source before --falsify runs"},
		{"`tsp redcheck --falsify`", "the mechanical green-half check"},
		{"names `witness`", "only the tests the command names witness count"},
		{"`wrong_reason` test is not a witness", "a test that fails for another reason is not evidence"},
		{"never revert by hand", "the command owns the restore"},
		{"except the candidate fix", "the sanctioned exception to the no-source-change rule"},
	} {
		if !strings.Contains(text, want.phrase) {
			t.Errorf("test-strategy no longer names %q: %s", want.phrase, want.contract)
		}
	}
	if !strings.Contains(string(skillData), "confirm it fails because\n   the contract is violated") {
		t.Error("SKILL.md must require confirming a red test fails because the contract is violated")
	}
	if strings.Contains(text, "the tree is the arbiter") {
		t.Error("test-strategy still carries the pinning-claim gate written for a gap the measurement did not show")
	}
}

func TestTestStrategySkillLinksEveryReferenceFile(t *testing.T) {
	skillData, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	entries, err := fs.ReadDir(Skills(), "test-strategy/references")
	if err != nil {
		t.Fatalf("references dir missing: %v", err)
	}
	body := string(skillData)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		trigger := "Read `references/" + entry.Name() + "`"
		if !strings.Contains(body, trigger) {
			t.Errorf("SKILL.md is missing trigger %q for reference file %s", trigger, entry.Name())
		}
	}
}

// test-strategy routes a surface it cannot judge alone to the sibling that owns it: a repository with a RAG
// pipeline, an LLM, infrastructure or a database gets that sibling's probes. Every sibling it names is embedded,
// so a route never points at a skill sync does not install.
func TestTestStrategyRoutesSpecialSurfacesToEmbeddedSiblings(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/references/special-surfaces.md")
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	owners := []string{"rag-audit-evaluator", "llm-eval-design", "llm-redteam", "agent-eval", "iac-safe-auditor",
		"database-persistence-testing", "messaging-eventdriven-testing", "contract-compat-testing",
		"crash-and-process-testing", "resilience-fault-injection", "appsec-adversarial-auditor"}
	for _, o := range owners {
		if !strings.Contains(body, "`"+o+"`") {
			t.Errorf("test-strategy does not route to `%s`", o)
		}
	}
	embedded := map[string]bool{}
	for _, n := range SkillNames() {
		embedded[n] = true
	}
	for _, m := range regexp.MustCompile("`([a-z]+(?:-[a-z]+)+)`").FindAllStringSubmatch(body, -1) {
		if !embedded[m[1]] {
			t.Errorf("the route step names `%s`, which is not an embedded skill", m[1])
		}
	}
}

// The router decides a technique per promise instead of running every technique everywhere, and a promise the
// requirement leaves undefined is asked rather than guessed. This pins the step, the criteria it reads and the
// plan section it writes: a citation to a file sync does not install sends a run to nothing.
func TestTestStrategyDecidesTheTechniquePerPromise(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/references/plan-and-audit.md")
	if err != nil {
		t.Fatalf("references/plan-and-audit.md missing: %v", err)
	}
	body := string(data)
	for _, want := range []struct{ phrase, contract string }{
		{"## 6a. Technique Decisions", "the router step"},
		{"`references/verification-techniques.md`", "the criteria the run reads before choosing a technique"},
		{"**with its reason**", "a decision without a reason is a label, not a decision"},
		{"`open-question` with `-` in the", "a promise with no stated expected result chooses no technique"},
		{"never write a test that asserts a guessed value", "the guess is what the step exists to prevent"},
		{"`tsp plan gaps` counts an open question as owed", "an open question cannot read as complete coverage"},
		{"Every promise decides all six techniques", "a promise that omits a technique is refused, not routed"},
	} {
		if !strings.Contains(body, want.phrase) {
			t.Errorf("test-strategy no longer names %q: %s", want.phrase, want.contract)
		}
	}

	criteria, err := fs.ReadFile(Skills(), "test-strategy/references/verification-techniques.md")
	if err != nil {
		t.Fatalf("the criteria file the step cites is not embedded: %v", err)
	}
	// Every technique of this milestone answers the same three questions, and the controls are the half the bench
	// measures: a criterion with no control cannot show that the router stays quiet where it should.
	for _, want := range []string{
		"## Real-run validation", "## Integration rehearsal", "## Model-based stateful testing",
		"## Record and replay, differentially", "## Environment matrix", "## Metamorphic relations",
		"## Change-impact ordering (not applicability)",
	} {
		// The table decides in a closed vocabulary, so the identifiers the code accepts are the ones the criteria name:
		// a run that copies a heading instead of a slug would have its decision refused with no way to discover the right
		// name from the file it is reading.
		for _, name := range []string{"`real-run-validation`", "`integration-rehearsal`", "`model-based`", "`record-replay`", "`environment-matrix`", "`metamorphic`"} {
			if !strings.Contains(string(criteria), name) {
				t.Errorf("the criteria never name the technique %s the router accepts", name)
			}
		}
		if !strings.Contains(string(criteria), "The vocabulary is closed") {
			t.Error("the criteria do not say the vocabulary is closed, so an invented technique reads as valid")
		}
		if !strings.Contains(string(criteria), want) {
			t.Errorf("the criteria file never states when %q applies", strings.TrimPrefix(want, "## "))
		}
	}
	if got := strings.Count(string(criteria), "**Control:**"); got < 7 {
		t.Errorf("criteria carry %d controls, want one per technique: a technique with no control cannot show over-application", got)
	}

	plan, err := fs.ReadFile(Skills(), "test-strategy/assets/test-plan-template.md")
	if err != nil {
		t.Fatalf("plan template missing: %v", err)
	}
	if !strings.Contains(string(plan), "## Technique decisions") {
		t.Error("the plan template has nowhere to record the decision, so the router writes it nowhere sync installs")
	}
	if !strings.Contains(string(plan), "Every promise decides all six") {
		t.Error("the plan template does not say every promise decides every technique, so a partial table reads as complete")
	}
}

// Issue #713: pgvector/pgvector:pg16 declares VOLUME /var/lib/postgresql/data, and Docker creates that
// anonymous volume even when PGDATA points elsewhere (measured 2026-12-18: tmpfs on /pgdata alone left
// volumes 12 -> 13; tmpfs on both paths left 12 -> 12). The recipe, the compose example and the helper
// must tmpfs the declared volume path too, and neither may claim PGDATA alone avoids the anonymous volume.
func TestDockerTestContainersTmpfsCoversTheDeclaredPgVolume(t *testing.T) {
	skill, err := fs.ReadFile(Skills(), "docker-test-containers/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	script, err := fs.ReadFile(Skills(), "docker-test-containers/assets/ephemeral-pg.sh")
	if err != nil {
		t.Fatalf("ephemeral-pg.sh missing: %v", err)
	}
	const recipeTmpfs = "--tmpfs /var/lib/postgresql/data:rw,size=16m,mode=1777"
	if !strings.Contains(string(skill), recipeTmpfs) {
		t.Errorf("SKILL.md Postgres recipe is missing %q", recipeTmpfs)
	}
	const composeTmpfs = "/var/lib/postgresql/data:size=16m,mode=1777"
	if !strings.Contains(string(skill), composeTmpfs) {
		t.Errorf("SKILL.md compose example is missing a tmpfs on the declared volume path %q", composeTmpfs)
	}
	const scriptTmpfs = "/var/lib/postgresql/data:rw,size=16m,mode=1777"
	if !strings.Contains(string(script), scriptTmpfs) {
		t.Errorf("ephemeral-pg.sh is missing a tmpfs on the declared volume path %q", scriptTmpfs)
	}
	const wrongClaim = "`PGDATA` points **outside** the image's declared `VOLUME`, so no anonymous volume is created"
	if strings.Contains(string(skill), wrongClaim) {
		t.Errorf("SKILL.md still claims %q", wrongClaim)
	}
}

// Issue #719: redis:7-alpine declares VOLUME /data, so Docker creates that anonymous volume even with
// snapshots and AOF disabled (measured 2026-12-18: volumes 12 -> 13, startup to PONG 463 ms). The recipe
// must tmpfs the declared path too (measured fix: --tmpfs /data:rw,size=16m,mode=1777 left volumes 12 -> 12,
// readiness PONG in 412 ms), and may not claim disabling snapshots and the AOF alone avoids the volume.
func TestDockerTestContainersRedisTmpfsCoversTheDeclaredVolume(t *testing.T) {
	skill, err := fs.ReadFile(Skills(), "docker-test-containers/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	const recipeTmpfs = "--tmpfs /data:rw,size=16m,mode=1777"
	if !strings.Contains(string(skill), recipeTmpfs) {
		t.Errorf("SKILL.md Redis recipe is missing %q", recipeTmpfs)
	}
	const wrongClaim = "Disabling both snapshots and the AOF keeps Redis entirely out of the filesystem."
	if strings.Contains(string(skill), wrongClaim) {
		t.Errorf("SKILL.md still claims %q", wrongClaim)
	}
}
