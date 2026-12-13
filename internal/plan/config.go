package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ConfigName is the canonical repository-local declaration read from the worktree root.
const ConfigName = ".tsp.json"

// LegacyConfigName is an older declaration name that remains readable for compatibility.
const LegacyConfigName = ".rdd-plus.json"

// The testing gate levels a repository can declare. Ask is the zone where a human is consulted once
// before TSP runs; always and never are the two settled answers the repository owns.
const (
	GateAsk    = "ask"
	GateAlways = "always"
	GateNever  = "never"
)

// Reader reads a file's text; nil means os.ReadFile.
type Reader func(path string) (string, error)

type declaration struct {
	planPath     string
	run          string
	sandboxImage string
	gate         string
}

var runSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,63}$`)

// declarationKeys are the keys a repository declaration may carry. The first four are resolved here;
// recording and environments are read by the commands that consume them (tsp replay, tsp matrix) through
// DeclaredValue, and they are documented in .tsp.json, so the shared reader must accept them: a repository
// that declares what the CLI reference documents would otherwise be refused as unknown by every command
// that reads the declaration. Their values stay each command's business, behind one shape check.
var declarationKeys = map[string]bool{
	"planPath":     true,
	"run":          true,
	"sandboxImage": true,
	"gate":         true,
	"recording":    true,
	"environments": true,
}

// readDeclarationObject answers the declaration's name and its raw values once the shape every command
// shares is settled: one file at the root, one value per key, no unknown key. Parsing a value stays each
// command's business, so a key this package does not resolve itself is still declared once and spelled right.
func readDeclarationObject(root string, read Reader) (string, map[string]json.RawMessage, error) {
	if read == nil {
		read = func(path string) (string, error) {
			body, err := os.ReadFile(path)
			return string(body), err
		}
	}
	name, body, err := readDeclarationFile(root, read)
	if err != nil || name == "" {
		return "", nil, err
	}

	var fields map[string]json.RawMessage
	if key, twice := duplicateKey(body); twice {
		return "", nil, fmt.Errorf("%s: %s is declared twice: one key, one value", name, key)
	}
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		return "", nil, fmt.Errorf("%s: %w", name, err)
	}
	if fields == nil {
		return "", nil, fmt.Errorf("%s: declaration must be a JSON object", name)
	}
	// The key check must be a map check: Go's decoder matches struct field names case-insensitively,
	// so {"planpath": ...} would decode into the field and DisallowUnknownFields would not refuse it.
	// Checking the exact key is what makes a typo fail closed.
	for key := range fields {
		if !declarationKeys[key] {
			return "", nil, fmt.Errorf("%s: unknown field %q", name, key)
		}
	}
	return name, fields, nil
}

// readDeclaration reads the repository declaration once and resolves both keys. A declaration that
// cannot be read, does not parse, or carries an unusable value is an error: a typo must never read as
// "nothing declared".
func readDeclaration(root string, read Reader) (declaration, error) {
	name, fields, err := readDeclarationObject(root, read)
	if err != nil || name == "" {
		return declaration{}, err
	}

	var d declaration
	if declared, present := fields["planPath"]; present {
		if err := json.Unmarshal(declared, &d.planPath); err != nil {
			return declaration{}, fmt.Errorf("%s: planPath must be a string: %w", name, err)
		}
		if strings.TrimSpace(d.planPath) == "" {
			return declaration{}, fmt.Errorf("%s: planPath is empty", name)
		}
		if err := ValidatePlanPath(name, d.planPath); err != nil {
			return declaration{}, err
		}
	}
	if declared, present := fields["run"]; present {
		if err := json.Unmarshal(declared, &d.run); err != nil {
			return declaration{}, fmt.Errorf("%s: run must be a string: %w", name, err)
		}
		if err := ValidateRun(name, d.run); err != nil {
			return declaration{}, err
		}
	}
	if declared, present := fields["sandboxImage"]; present {
		if err := json.Unmarshal(declared, &d.sandboxImage); err != nil {
			return declaration{}, fmt.Errorf("%s: sandboxImage must be a string: %w", name, err)
		}
		if strings.TrimSpace(d.sandboxImage) == "" {
			return declaration{}, fmt.Errorf("%s: sandboxImage is empty", name)
		}
		// One image reference, not a command line: the value is passed to docker as a single argument,
		// and a value with a space in it would be read as something the repository never meant.
		if strings.TrimSpace(d.sandboxImage) != d.sandboxImage || strings.ContainsAny(d.sandboxImage, " \t") {
			return declaration{}, fmt.Errorf("%s: sandboxImage %q is not a single image reference", name, d.sandboxImage)
		}
	}
	if declared, present := fields["gate"]; present {
		if err := json.Unmarshal(declared, &d.gate); err != nil {
			return declaration{}, fmt.Errorf("%s: gate must be one of %q, %q or %q: %w", name, GateAsk, GateAlways, GateNever, err)
		}
		switch d.gate {
		case GateAsk, GateAlways, GateNever:
		default:
			return declaration{}, fmt.Errorf("%s: gate %q is not one of %q, %q or %q", name, d.gate, GateAsk, GateAlways, GateNever)
		}
	}
	return d, nil
}

// readDeclarationFile answers the name and body of the declaration the root carries: ConfigName, then
// the legacy names, else no name at all. Multiple present files fail closed, because silently choosing one
// would audit a plan the operator did not mean.
func readDeclarationFile(root string, read Reader) (string, string, error) {
	var found []string
	var body string
	for _, name := range []string{ConfigName, ".tpp.json", LegacyConfigName} {
		text, err := read(filepath.Join(root, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", name, err)
		}
		if len(found) == 0 {
			body = text
		}
		found = append(found, name)
	}
	switch len(found) {
	case 0:
		return "", "", nil
	case 1:
		return found[0], body, nil
	default:
		return "", "", fmt.Errorf("multiple declarations are present at the worktree root: %s", strings.Join(found, ", "))
	}
}

// DeclaredValue decodes the declaration's value for key into dest, naming the file and the shape the key
// must have when it cannot. recording and environments are documented keys this package accepts but does
// not parse itself: their owners read them here, so one declaration keeps one contract — the accepted file
// names, the precedence, the one-declaration rule, the unknown and repeated keys — and a value of the wrong
// shape is refused by name instead of reading as "nothing declared". present is false when the root
// declares nothing or omits the key.
func DeclaredValue(root, key, shape string, read Reader, dest any) (bool, error) {
	name, fields, err := readDeclarationObject(root, read)
	if err != nil || name == "" {
		return false, err
	}
	value, present := fields[key]
	if !present {
		return false, nil
	}
	if err := json.Unmarshal(value, dest); err != nil {
		return false, fmt.Errorf("%s: %s must be %s: %w", name, key, shape, err)
	}
	return true, nil
}

// DeclaredPath returns the repository-relative plan the root declares, or "" when the root declares
// nothing.
func DeclaredPath(root string, read Reader) (string, error) {
	d, err := readDeclaration(root, read)
	return d.planPath, err
}

// DeclaredSandboxImage returns the image plan admit --sandbox runs in when the root declares one,
// or "" when no sandboxImage key is present. It exists so a repository whose commands need a
// particular image (git, bash) declares it once instead of carrying a flag on every admit, and the
// flag still wins: an explicit --sandbox-image is the operator's decision over the repository's.
func DeclaredSandboxImage(root string, read Reader) (string, error) {
	d, err := readDeclaration(root, read)
	return d.sandboxImage, err
}

// DeclaredRun returns the active run the root declares, or "" when no run key is present.
func DeclaredRun(root string, read Reader) (string, error) {
	d, err := readDeclaration(root, read)
	return d.run, err
}

// DeclaredGate returns the testing gate level the root declares, or "" when the root declares none.
// An empty answer is not "never": it means the caller falls back to the runtime signal, so a session
// running the Gentle harness gates and a standalone session asks.
func DeclaredGate(root string, read Reader) (string, error) {
	d, err := readDeclaration(root, read)
	return d.gate, err
}

// duplicateKey names the first key the declaration states twice. encoding/json settles a repeated
// key by keeping the last one, which turns a merge that joined both sides of a gate into a live
// policy change: {"gate":"always","gate":"never"} would read as never and silence the gate without
// a word. Two answers to one question have no answer, so the declaration is refused instead.
func duplicateKey(body string) (string, bool) {
	dec := json.NewDecoder(strings.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", false
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		key, ok := tok.(string)
		if !ok {
			return "", false
		}
		if seen[key] {
			return key, true
		}
		seen[key] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return "", false
		}
	}
	return "", false
}

// Resolve returns the effective plan path and declared run for a worktree in one declaration read.
func Resolve(root string, read Reader) (string, string, error) {
	d, err := readDeclaration(root, read)
	if err != nil {
		return "", "", err
	}
	if d.planPath == "" {
		d.planPath = DefaultPath
	}
	return d.planPath, d.run, nil
}

// ResolvePath is the effective plan path for a worktree: the declaration when there is one, else
// DefaultPath.
func ResolvePath(root string, read Reader) (string, error) {
	path, _, err := Resolve(root, read)
	return path, err
}

// ResolveRun is the effective declared run for a worktree, or "" when no run key is present.
func ResolveRun(root string, read Reader) (string, error) {
	_, run, err := Resolve(root, read)
	return run, err
}

// ValidateRun refuses an empty, malformed, or reserved run slug.
func ValidateRun(source, s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%s must name a run", source)
	}
	if !runSlugRe.MatchString(s) {
		return fmt.Errorf("%s must be a valid run slug [a-z0-9][a-z0-9-]{1,63}: %q", source, s)
	}
	if s == "all" || s == "none" {
		return fmt.Errorf("%s cannot use reserved run %q", source, s)
	}
	return nil
}

// ResolveFromRoot turns a --path value into the file to read: an absolute value is taken as given, a
// relative one is resolved against root under the same containment rule the declaration obeys.
func ResolveFromRoot(root, source, p string) (string, error) {
	if filepath.IsAbs(p) {
		return p, nil
	}
	if err := ValidatePlanPath(source, p); err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.Clean(p)), nil
}

// ValidatePlanPath rejects a declaration path that is not repository-relative or that escapes the
// worktree. source names where the value came from (the config file, or the flag) for the message.
func ValidatePlanPath(source, p string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("%s must name a plan path", source)
	}
	if filepath.IsAbs(p) {
		return fmt.Errorf("%s must be repository-relative: %q is absolute", source, p)
	}
	clean := filepath.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s escapes the worktree: %q", source, p)
	}
	return nil
}
