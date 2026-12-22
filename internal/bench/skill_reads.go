package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

var (
	readToolNames  = map[string]bool{"read": true, "read_file": true, "view_file": true}
	shellToolNames = map[string]bool{"bash": true, "sh": true, "shell": true, "run_command": true, "exec": true, "command_execution": true}
	readArgKeys    = []string{"path", "Path", "file_path", "AbsolutePath", "absolute_path", "TargetFile", "target_file", "file"}
	shellArgKeys   = []string{"command", "CommandLine", "command_line", "cmd"}
)

// skillScope identifies the workspace and installed skill directories for one runner invocation.
// A zero skillScope (configured == false) means those directories are unknown or unavailable, so
// transcript parsing reports nil ("not recorded") instead of guessing from path names.
type skillScope struct {
	configured bool
	workspace  string
	skillsDirs []string
}

func runnerSkillScope(runner, ws, cfgDir string) skillScope {
	if cfgDir == "" {
		return skillScope{}
	}
	if info, err := os.Stat(cfgDir); err != nil || !info.IsDir() {
		return skillScope{}
	}
	var dirs []string
	switch runner {
	case RunnerAgy:
		dirs = []string{filepath.Join(cfgDir, IsolatedHomeDir, ".gemini", "config", "skills")}
	case RunnerPi, RunnerReview:
		var ok bool
		dirs, ok = piSkillDirs(cfgDir)
		if !ok {
			return skillScope{}
		}
	default: // RunnerClaude, RunnerCodex, ""
		dirs = []string{filepath.Join(cfgDir, "skills")}
	}
	return newSkillScope(ws, dirs...)
}

// piSkillDirs collects the skill roots configured in a Pi agent directory: the absolute paths
// written into settings.json (which remain pointing at the original temp config dir after
// cloneAgentConfig copies the directory for a run) and cfgDir/skills when present.
func piSkillDirs(cfgDir string) ([]string, bool) {
	var dirs []string
	add := func(d string) {
		if d == "" {
			return
		}
		if !filepath.IsAbs(d) {
			d = filepath.Join(cfgDir, d)
		}
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	known := false
	if data, err := os.ReadFile(filepath.Join(cfgDir, "settings.json")); err == nil {
		var settings struct {
			Skills []string `json:"skills"`
		}
		if json.Unmarshal(data, &settings) != nil {
			return nil, false
		}
		known = true
		for _, d := range settings.Skills {
			add(d)
		}
	} else if !os.IsNotExist(err) {
		return nil, false
	}
	if st, err := os.Stat(filepath.Join(cfgDir, "skills")); err == nil && st.IsDir() {
		add(filepath.Join(cfgDir, "skills"))
		known = true
	}
	return dirs, known
}

func normalizeScopeDir(d string) string {
	if d == "" {
		return ""
	}
	abs, err := filepath.Abs(d)
	if err != nil {
		return ""
	}
	return resolveExistingPath(filepath.Clean(abs))
}

func newSkillScope(ws string, skillsDirs ...string) skillScope {
	s := skillScope{configured: true, workspace: normalizeScopeDir(ws)}
	for _, d := range skillsDirs {
		if resolved := normalizeScopeDir(d); resolved != "" && !slices.Contains(s.skillsDirs, resolved) {
			s.skillsDirs = append(s.skillsDirs, resolved)
		}
	}
	return s
}

type skillReadTracker struct {
	scope      skillScope
	recognized bool
	seen       map[string]bool
}

func newSkillReadTracker(scope skillScope) skillReadTracker {
	return skillReadTracker{scope: scope}
}

func (t *skillReadTracker) markRecognized() {
	t.recognized = true
}

func (t *skillReadTracker) addPath(raw string) {
	rel := extractSkillPath(raw, t.scope)
	if rel == "" {
		return
	}
	if t.seen == nil {
		t.seen = map[string]bool{}
	}
	t.seen[rel] = true
}

// addCommand scans a shell command in a single pass, preserving quoted paths with spaces while
// also breaking apart nested quotes and call punctuation (e.g. python -c 'open("...")').
func (t *skillReadTracker) addCommand(cmd string) {
	if !t.scope.configured || len(t.scope.skillsDirs) == 0 {
		return
	}
	var cur strings.Builder
	var quote byte
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := strings.Trim(cur.String(), "\"'(),;`")
		cur.Reset()
		if !filepath.IsAbs(tok) {
			if i := strings.IndexByte(tok, '='); i >= 0 {
				tok = strings.Trim(tok[i+1:], "\"'(),;`")
			}
		}
		if tok == "" {
			return
		}
		if !filepath.IsAbs(tok) && strings.ContainsAny(tok, " \t") {
			for _, sub := range strings.Fields(tok) {
				t.addPath(sub)
			}
			return
		}
		t.addPath(tok)
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if quote == '"' && c == '\\' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if c == '\'' || c == '"' || strings.IndexByte("(),;<>&|\n\r", c) >= 0 {
				flush()
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case ' ', '\t', '\n', '\r', ';', '|', '&', '<', '>', '(', ')', ',', '`':
			flush()
		case '\\':
			if i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
			}
		default:
			cur.WriteByte(c)
		}
	}
	flush()
}

func (t *skillReadTracker) addToolCall(name string, rawArgs json.RawMessage) {
	if !t.scope.configured || len(t.scope.skillsDirs) == 0 || len(rawArgs) == 0 {
		return
	}
	tool := strings.ToLower(strings.TrimSpace(name))
	isRead := readToolNames[tool]
	isShell := shellToolNames[tool]
	if !isRead && !isShell && tool != "" {
		return
	}
	var args map[string]any
	if json.Unmarshal(rawArgs, &args) != nil {
		return
	}
	if isRead || tool == "" {
		for _, k := range readArgKeys {
			if s, ok := args[k].(string); ok {
				t.addPath(s)
			}
		}
	}
	if isShell || tool == "" {
		for _, k := range shellArgKeys {
			if s, ok := args[k].(string); ok {
				t.addCommand(s)
			}
		}
	}
}

func (t *skillReadTracker) result(scanErr error) []string {
	if scanErr != nil || !t.recognized || !t.scope.configured {
		return nil
	}
	out := make([]string, 0, len(t.seen))
	for p := range t.seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func extractSkillPath(raw string, scope skillScope) string {
	if !scope.configured || len(scope.skillsDirs) == 0 {
		return ""
	}
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasSuffix(s, "/") || strings.HasSuffix(s, "\\") || !filepath.IsAbs(s) {
		return ""
	}
	resolved := resolveExistingPath(filepath.Clean(s))
	if scope.workspace != "" {
		if _, ok := relWithinDir(resolved, scope.workspace); ok {
			return ""
		}
	}
	for _, root := range scope.skillsDirs {
		if rel, ok := relWithinDir(resolved, root); ok {
			rel = filepath.ToSlash(rel)
			if strings.Contains(rel, "/") && !strings.ContainsAny(rel, "*?[]{}") {
				if info, err := os.Stat(resolved); err == nil && info.IsDir() {
					return ""
				}
				return rel
			}
		}
	}
	return ""
}

func relWithinDir(target, root string) (string, bool) {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

func mergeSkillReads(dst, src []string) []string {
	if src == nil {
		if len(dst) == 0 {
			return nil
		}
		return dst
	}
	out := make([]string, 0, len(dst)+len(src))
	for _, list := range [][]string{dst, src} {
		for _, p := range list {
			if p != "" && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

func tallySkillReads(cases []Result) (int, map[string]int) {
	recorded := 0
	var counts map[string]int
	for _, r := range cases {
		if r.SkillReads == nil {
			continue
		}
		recorded++
		if counts == nil {
			counts = map[string]int{}
		}
		seen := map[string]bool{}
		for _, p := range r.SkillReads {
			if p != "" && !seen[p] {
				seen[p] = true
				counts[p]++
			}
		}
	}
	return recorded, counts
}

func skillReadsSection(agg Aggregate) string {
	recorded, counts := agg.SkillReadsRecorded, agg.SkillReads
	if counts == nil && recorded == 0 {
		recorded, counts = tallySkillReads(agg.Cases)
	}
	if recorded == 0 {
		return "\n## Skill reads\n\nnot recorded\n"
	}
	total := max(len(agg.Cases), recorded)
	if len(counts) == 0 {
		return fmt.Sprintf("\n## Skill reads (recorded: %d/%d runs)\n\nnone opened\n", recorded, total)
	}
	files := make([]string, 0, len(counts))
	for f := range counts {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool {
		if counts[files[i]] != counts[files[j]] {
			return counts[files[i]] > counts[files[j]]
		}
		return files[i] < files[j]
	})
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Skill reads (recorded: %d/%d runs)\n\n| file | runs |\n|---|---|\n", recorded, total)
	for _, f := range files {
		fmt.Fprintf(&b, "| %s | %d/%d |\n", f, counts[f], recorded)
	}
	return b.String()
}
