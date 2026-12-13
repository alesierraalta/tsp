// Package matrix runs a change's checks in every environment a project declares (runtime versions, images) and
// reports which combination fails. Code that is correct on one runtime can fail on another: a check that ran in one
// environment says nothing about the others, so an environment that could not be provisioned is unavailable, never
// passed.
package matrix

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/plan"
)

// Verdict is the outcome of the suite in one environment.
type Verdict string

const (
	Pass        Verdict = "pass"
	Fail        Verdict = "fail"
	Unavailable Verdict = "unavailable" // the environment could not be provisioned or could not start the suite
)

// Env is one environment: a name, and how it is provisioned ("path:<bin dir>" prepends a runtime's bin directory to
// PATH; "docker:<image>" runs the suite in a container).
type Env struct {
	Name string
	Spec string
}

// Row is the result of the suite in one environment.
type Row struct {
	Env     string  `json:"env"`
	Runtime string  `json:"runtime,omitempty"`
	Verdict Verdict `json:"verdict"`
	Detail  string  `json:"detail,omitempty"`
}

// Report is the whole matrix: what the project declares, the matrix verdict, and one row per environment.
type Report struct {
	Declared string `json:"declared,omitempty"`
	Matrix   string `json:"matrix"`
	Rows     []Row  `json:"environments"`
	// MinimumMissing is set when the project declares a minimum runtime and no environment runs it.
	MinimumMissing bool `json:"minimum_missing,omitempty"`
}

// Declaration is the runtime range a project states: the runtime, the range as written, and its minimum.
type Declaration struct {
	Runtime string // "node" or "go"
	Range   string
	Minimum string // "18" for node, "1.22" for go
}

// String is the declaration as a person reads it.
func (d Declaration) String() string {
	if d.Runtime == "" {
		return ""
	}
	return d.Runtime + " " + d.Range
}

var (
	firstVersion = regexp.MustCompile(`[0-9]+(\.[0-9]+)?`)
	goDirective  = regexp.MustCompile(`(?m)^go\s+([0-9]+\.[0-9]+)`)
)

// Declared reads the supported range the project writes down: package.json's engines.node, else go.mod's go
// directive. A project that states none declares nothing, and no minimum is owed.
func Declared(dir string) Declaration {
	if raw, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct {
			Engines map[string]string `json:"engines"`
		}
		if json.Unmarshal(raw, &pkg) == nil {
			if r := strings.TrimSpace(pkg.Engines["node"]); r != "" {
				major, _, _ := strings.Cut(firstVersion.FindString(r), ".")
				return Declaration{Runtime: "node", Range: r, Minimum: major}
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		if m := goDirective.FindStringSubmatch(string(raw)); m != nil {
			return Declaration{Runtime: "go", Range: ">=" + m[1], Minimum: m[1]}
		}
	}
	return Declaration{}
}

// DeclaredEnvironments reads "environments" from the repository declaration through the shared reader,
// sorted by name so the matrix runs in a stable order. The declaration names, the one-declaration rule and
// the unknown, repeated and wrongly shaped keys are that reader's contract, so this package keeps only the
// value's meaning: an object of environment name to spec.
func DeclaredEnvironments(dir string) ([]Env, error) {
	var declared map[string]string
	present, err := plan.DeclaredValue(dir, "environments", "an object of environment name to spec", nil, &declared)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, nil
	}
	var envs []Env
	for name, spec := range declared {
		envs = append(envs, Env{Name: name, Spec: spec})
	}
	sort.Slice(envs, func(i, j int) bool { return envs[i].Name < envs[j].Name })
	return envs, nil
}

// ParseEnv reads one --env value, name=spec.
func ParseEnv(v string) (Env, error) {
	name, spec, ok := strings.Cut(v, "=")
	if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(spec) == "" {
		return Env{}, fmt.Errorf("--env %q: want name=path:<bin dir> or name=docker:<image>", v)
	}
	if !strings.HasPrefix(spec, "path:") && !strings.HasPrefix(spec, "docker:") {
		return Env{}, fmt.Errorf("--env %q: the environment is provisioned by path:<bin dir> or docker:<image>", v)
	}
	return Env{Name: name, Spec: spec}, nil
}

// Runner probes an environment's runtime version and runs the suite in it. Probe answers "" when the environment
// does not provide the runtime; Run answers whether the suite passed, its output, and an error when the environment
// could not run it at all.
type Runner struct {
	Probe func(env Env, runtime string) (version string, err error)
	Run   func(env Env) (passed bool, output string, err error)
}

// Run runs the suite in every environment and judges the matrix against the declaration.
func Run(envs []Env, decl Declaration, r Runner) Report {
	report := Report{Declared: decl.String()}
	minimumSeen := false
	for _, env := range envs {
		row := Row{Env: env.Name}
		if decl.Runtime != "" {
			version, err := r.Probe(env, decl.Runtime)
			if err != nil {
				row.Verdict, row.Detail = Unavailable, err.Error()
				report.Rows = append(report.Rows, row)
				continue
			}
			row.Runtime = decl.Runtime + " " + version
			minimumSeen = minimumSeen || runsMinimum(decl, version)
		}
		passed, output, err := r.Run(env)
		switch {
		case err != nil:
			row.Verdict, row.Detail = Unavailable, err.Error()
		case passed:
			row.Verdict = Pass
		default:
			row.Verdict, row.Detail = Fail, failureDetail(output)
		}
		report.Rows = append(report.Rows, row)
	}
	switch {
	case len(envs) == 1:
		report.Matrix = "not applicable: one environment declared, so the suite ran once"
	case decl.Minimum != "" && !minimumSeen:
		report.MinimumMissing = true
		report.Matrix = fmt.Sprintf("unavailable: the declared minimum %s %s runs in no environment, so the range is not covered", decl.Runtime, decl.Minimum)
	default:
		report.Matrix = fmt.Sprintf("ran %d environments", len(envs))
	}
	return report
}

// runsMinimum reports whether a probed version is the declared minimum: the same Node major, or the same Go
// major.minor.
func runsMinimum(decl Declaration, version string) bool {
	v := strings.TrimPrefix(strings.TrimPrefix(version, "v"), "go")
	switch decl.Runtime {
	case "node":
		major, _, _ := strings.Cut(v, ".")
		return major == decl.Minimum
	case "go":
		return v == decl.Minimum || strings.HasPrefix(v, decl.Minimum+".")
	}
	return false
}

// failureDetail is what a reader needs from a failed suite: the first line that names an error, which a long stack
// would push out of any tail, then the end of the output, where runners print their summary.
func failureDetail(output string) string {
	end := tail(output, 300)
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); strings.Contains(line, "Error") && !strings.Contains(end, line) {
			return line + " … " + end
		}
	}
	return end
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = "…" + s[len(s)-n:]
	}
	return s
}

// Exit is the status a matrix carries: 1 when the suite failed in any environment, else 2 when an environment could
// not run or the declared minimum ran nowhere, else 0.
func Exit(r Report) int {
	unjudged := r.MinimumMissing
	for _, row := range r.Rows {
		switch row.Verdict {
		case Fail:
			return 1
		case Unavailable:
			unjudged = true
		}
	}
	if unjudged {
		return 2
	}
	return 0
}
