package bench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/buildinfo"
)

// Provenance is the instrument a reading was taken with. Two numbers are comparable only when
// these agree; a comparison that cannot say which of them moved is not a delta.
type Provenance struct {
	MetricsVersion int `json:"metrics_version"`
	// UsageMetricsVersion identifies the meaning of the token counters and the cache hit rate; a reading
	// written before the field exists reads as version 1. It is versioned apart from MetricsVersion because
	// the score counters did not change when the hit-rate formula did, and a comparison across the two must
	// stay possible for every other metric.
	UsageMetricsVersion int    `json:"usage_metrics_version,omitempty"`
	Scorer              string `json:"scorer"` // build revision that produced the numbers
	Model               string `json:"model"`
	Runner              string `json:"runner"` // pi | claude
	// EscalateModel names the model a run fell back to when its first attempt pinned nothing; empty for a reading
	// that ran one model, so an escalated reading is never compared with a plain one unawares.
	EscalateModel string `json:"escalate_model,omitempty"`
	// Rounds is how many rounds each run made when above 1; zero for a one-pass reading, so a reading whose runs
	// made several passes is never compared with a one-pass one.
	Sessions     int    `json:"sessions,omitempty"`
	Rounds       int    `json:"rounds,omitempty"`
	SkillVersion string `json:"skill_version"`
	Corpus       string `json:"corpus"` // digest of cases, requests and runs per case
	Cases        int    `json:"cases"`
	Runs         int    `json:"runs"` // runs per case
	// FixLoop records that every run measured round 1, an agent fix and two round-2 arms. It is written only when
	// it is true, so a one-pass reading never carries a fix-loop provenance and two readings that differ on it are
	// refused by compare instead of being read as a delta.
	FixLoop     bool   `json:"fix_loop,omitempty"`
	AgentConfig string `json:"agent_config"` // bench | inherited | custom | unspecified
	// HeadlessLoop records that the product arm switched the opt-in headless loop on for this reading. It is written
	// only when it is true, so a reading that drove the loop and one that never did are refused by compare instead of
	// being read as a delta in the same instrument.
	HeadlessLoop bool   `json:"headless_loop,omitempty"`
	SkillsDigest string `json:"skills_digest,omitempty"` // digest of the skills a throwaway config carried
	Environment  string `json:"environment"`             // os/arch of the instrument
	SuiteTools   string `json:"suite_tools,omitempty"`   // node and go versions the suites ran with
	Prompt       string `json:"prompt,omitempty"`        // the instruction every arm got, when it was not the bench prompt
}

// Agent-config modes identify whether a run used the isolated benchmark configuration or an operator-owned one.
const (
	ConfigBench    = "bench"
	ConfigBenchAll = "bench-all" // isolated like bench, with every embedded skill so routed siblings can load
	ConfigNone     = "none"      // isolated like bench, with no skill at all: the bare-agent baseline
	// ConfigProduct is the bench config plus the tsp Pi extension installed as `tsp sync --hosts pi` installs it:
	// the arm measures the product a user runs, extension included, and is not comparable with a bench reading.
	ConfigProduct   = "product"
	ConfigInherited = "inherited"
	ConfigCustom    = "custom"
)

const unspecifiedConfig = "unspecified"

// SkillsDigest returns the stable digest of the relative skill file paths and their bytes. A config directory is
// accepted for callers that have not already selected its skills subdirectory.
func SkillsDigest(skillsRoot string) (string, error) {
	root, err := resolveSkillsRoot(skillsRoot)
	if err != nil {
		return "", err
	}
	files, err := filesystemSkillFiles(root)
	if err != nil {
		return "", err
	}
	return digestSkillFiles(files), nil
}

// VerifyBenchSkills refuses a throwaway config whose skill tree is missing, extra, or changed from the embedded
// skill under test (BenchSkill).
func VerifyBenchSkills(dir string) error { return verifySkillTree(dir, BenchSkill) }

// VerifyBenchAllSkills is VerifyBenchSkills for a bench-all config: every embedded skill, byte for byte.
func VerifyBenchAllSkills(dir string) error { return verifySkillTree(dir, AllSkills) }

func verifySkillTree(dir, embeddedRoot string) error {
	root, err := resolveSkillsRoot(filepath.Join(dir, "skills"))
	if err != nil {
		return err
	}
	actual, err := filesystemSkillFiles(root)
	if err != nil {
		return err
	}
	expected, err := embeddedSkillFiles(embeddedRoot)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(actual)+len(expected))
	seen := make(map[string]bool, len(actual)+len(expected))
	for name := range actual {
		seen[name] = true
		names = append(names, name)
	}
	for name := range expected {
		if !seen[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		got, present := actual[name]
		want, expectedPresent := expected[name]
		switch {
		case !present && expectedPresent:
			return fmt.Errorf("missing embedded skill file %s", name)
		case present && !expectedPresent:
			return fmt.Errorf("extra skill file %s", name)
		case !bytes.Equal(got, want):
			return fmt.Errorf("skill file %s differs from embedded bytes", name)
		}
	}
	return nil
}

// environment identifies the operating system and architecture of the instrument.
func environment() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// suiteTools records optional suite runtimes without making them a prerequisite for a benchmark run.
func suiteTools() string {
	var tools []string
	if version := commandVersion("node", "--version"); version != "" {
		tools = append(tools, "node "+version)
	}
	if version := commandVersion("go", "version"); version != "" {
		tools = append(tools, "go "+version)
	}
	return strings.Join(tools, "; ")
}

func commandVersion(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func resolveSkillsRoot(root string) (string, error) {
	if root == "" {
		return "", errors.New("skills directory is empty")
	}
	candidate := filepath.Join(root, "skills")
	if info, err := os.Stat(candidate); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("skills path %s is not a directory", candidate)
		}
		return candidate, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("skills path %s is not a directory", root)
	}
	return root, nil
}

func filesystemSkillFiles(root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("skill file %s is a symlink", name)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("skill path %s is not a regular file", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[name] = data
		return nil
	})
	return files, err
}

func embeddedSkillFiles(root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(assets.Skills(), root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(assets.Skills(), path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(path)] = data
		return nil
	})
	return files, err
}

func digestSkillFiles(files map[string][]byte) string {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var b strings.Builder
	for _, path := range paths {
		b.WriteString(part(path))
		b.WriteString(part(string(files[path])))
		b.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

func provenanceForRun(opts Options, corpus string, cases int) Provenance {
	p := Provenance{
		MetricsVersion:      MetricsVersion,
		UsageMetricsVersion: UsageMetricsVersion,
		Scorer:              buildinfo.Revision(),
		Model:               opts.Model,
		Runner:              effectiveRunner(opts.Runner),
		EscalateModel:       opts.EscalateModel,
		SkillVersion:        SkillVersion(opts.SkillFile),
		Corpus:              corpus,
		Cases:               cases,
		Runs:                opts.Runs,
		AgentConfig:         configMode(opts.ConfigMode),
		Environment:         environment(),
		SuiteTools:          suiteTools(),
		Prompt:              opts.Prompt,
	}
	if opts.Sessions > 1 {
		p.Sessions = opts.Sessions
	}
	if opts.Rounds > 1 {
		p.Rounds = opts.Rounds
	}
	if opts.FixLoop {
		p.FixLoop = true
	}
	// The product arm enables the loop in its own state root (EnableProductLoop), so its reading says so: a product
	// reading from before the loop and one after it are different products, not a delta.
	if opts.ConfigMode == ConfigProduct {
		p.HeadlessLoop = true
	}
	if opts.ConfigDir != "" {
		p.SkillsDigest, _ = SkillsDigest(opts.ConfigDir)
	}
	return p
}

func provenanceForRescore(agg Aggregate, skillVersion string) Provenance {
	p := agg.Provenance
	if p.MetricsVersion == 0 {
		p.MetricsVersion = 1
	}
	if p.Model == "" {
		p.Model = agg.Model
	}
	if p.SkillVersion == "" {
		p.SkillVersion = skillVersion
	}
	if p.Corpus == "" {
		p.Corpus = agg.Corpus
	}
	if p.Cases == 0 {
		p.Cases = distinctCaseCount(agg.Cases)
	}
	if p.Runs == 0 {
		p.Runs = agg.Runs
	}
	p.AgentConfig = configMode(p.AgentConfig)
	p.Scorer = buildinfo.Revision()
	p.MetricsVersion = MetricsVersion
	p.UsageMetricsVersion = UsageMetricsVersion
	return p
}

func aggregateProvenance(agg Aggregate) Provenance {
	p := agg.Provenance
	if p.MetricsVersion == 0 {
		p.MetricsVersion = 1
	}
	if p.UsageMetricsVersion == 0 {
		p.UsageMetricsVersion = 1
	}
	if p.Model == "" {
		p.Model = agg.Model
	}
	if p.SkillVersion == "" {
		p.SkillVersion = agg.SkillVersion
	}
	if p.Corpus == "" {
		p.Corpus = agg.Corpus
	}
	if p.Cases == 0 {
		p.Cases = distinctCaseCount(agg.Cases)
	}
	if p.Runs == 0 {
		p.Runs = agg.Runs
	}
	p.AgentConfig = configMode(p.AgentConfig)
	return p
}

func configMode(mode string) string {
	if mode == "" {
		return unspecifiedConfig
	}
	return mode
}

func effectiveRunner(runner string) string {
	if runner == "" {
		return RunnerClaude
	}
	return runner
}

func distinctCaseCount(results []Result) int {
	seen := map[string]bool{}
	for _, result := range results {
		seen[result.Case] = true
	}
	return len(seen)
}
