package assets

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// inputPacks are the generic packs the skill ships: an agent feeds one of them through the public entry
// points instead of choosing a handful of inputs by hand.
var inputPacks = []string{"text", "unicode", "numbers", "urls", "paths", "shell", "keys"}

// The reader's own test: it runs the shipped read.mjs over the shipped packs, so an encoding the reader
// cannot decode fails here rather than inside an agent's probe.
const inputsProbe = `import test from 'node:test';
import assert from 'node:assert/strict';
import { inputs } from './read.mjs';

test('quoted lines decode their escapes and comments never become inputs', () => {
  const text = inputs('text');
  assert.deepEqual(text.slice(0, 3), ['', '  ', '\t'], 'empty, whitespace-only and tab inputs');
  for (const want of [' a', 'a ', 'a\tb', 'a\nb', 'a\r\nb', 'a\u0000b', '\u0007', 'first\n\nsecond', '| a | b |\n\n| 1 | 2 |']) {
    assert.ok(text.includes(want), 'text.txt decodes ' + JSON.stringify(want));
  }
  assert.equal(text.filter((v) => v === '').length, 1, 'only the quoted empty line is empty');
  assert.ok(!text.some((v) => v.startsWith('#')), 'a comment line became an input');
});

test('the extension is optional and every pack loads', () => {
  assert.deepEqual(inputs('text.txt'), inputs('text'));
  for (const name of ['text', 'unicode', 'numbers', 'urls', 'paths', 'shell', 'keys']) {
    const values = inputs(name);
    assert.ok(values.length >= 20, name + '.txt carries ' + values.length + ' inputs');
    assert.ok(!values.some((v) => typeof v !== 'string' || v.startsWith('#')), name + '.txt decodes');
  }
});

test('unquoted values survive verbatim', () => {
  assert.ok(inputs('keys').includes('__proto__'), 'keys.txt carries the prototype key');
  assert.ok(inputs('shell').includes('--verbose'), 'shell.txt carries an option-looking value');
  assert.ok(inputs('numbers').includes('NaN'), 'numbers.txt carries NaN as a string');
  assert.ok(inputs('unicode').includes('\u212a'), 'unicode.txt carries the kelvin sign');
});

test('a missing pack fails loud', () => {
  assert.throws(() => inputs('missing'), /ENOENT/);
});
`

// packPasted is the test file the Go snippet is compiled in: the snippet is code an agent pastes, so a
// typo in it has to surface here, not in a probe the agent believes it ran.
const packPasted = `package pack

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

%s

func TestInputsDecodeTheShippedPack(t *testing.T) {
	values := inputs(t, "text.txt")
	if len(values) < 20 {
		t.Fatalf("decoded %d inputs", len(values))
	}
	for _, want := range []string{"", "  ", "\t", "a\x00b", "first\n\nsecond"} {
		if !has(values, want) {
			t.Errorf("inputs dropped %q", want)
		}
	}
	if has(values, "--verbose") || has(values, "# empty and whitespace-only") {
		t.Errorf("inputs kept something that is not an input: %q", values)
	}
}

func has(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
`

// The reader decodes the pack's two line forms, so an agent that only imports it gets every input.
func TestInputReaderDecodesEveryPack(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	entries, err := fs.ReadDir(Skills(), "test-strategy/assets/inputs")
	if err != nil {
		t.Fatalf("assets/inputs missing: %v", err)
	}
	files := map[string][]byte{"read.test.mjs": []byte(inputsProbe)}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") && entry.Name() != "read.mjs" {
			continue
		}
		body, err := fs.ReadFile(Skills(), "test-strategy/assets/inputs/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = body
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("node", "--test", "read.test.mjs")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}

// The Go snippet is pasted into a project's own test file, so it has to compile and decode there too.
func TestInputReaderGoSnippetCompilesAndDecodes(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	snippet, err := fs.ReadFile(Skills(), "test-strategy/assets/inputs/inputs.go.txt")
	if err != nil {
		t.Fatalf("inputs.go.txt missing: %v", err)
	}
	pack, err := fs.ReadFile(Skills(), "test-strategy/assets/inputs/text.txt")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string][]byte{
		"go.mod":         []byte("module pack\n\ngo 1.26\n"),
		"inputs_test.go": []byte(strings.Replace(packPasted, "%s", string(snippet), 1)),
		"text.txt":       pack,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the pasted reader does not run: %v\n%s", err, out)
	}
}

// The header is what lets the reader tell a note from an input, and an unquoted line with edge whitespace
// would silently be a different value after any editor touches the file.
func TestInputPacksKeepTheEncodingTheReaderAssumes(t *testing.T) {
	for _, name := range inputPacks {
		data, err := fs.ReadFile(Skills(), "test-strategy/assets/inputs/"+name+".txt")
		if err != nil {
			t.Fatalf("%s.txt missing: %v", name, err)
		}
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if len(lines) > 80 {
			t.Errorf("%s.txt has %d lines, want at most 80 so one pack stays one probe", name, len(lines))
		}
		for i, line := range lines[:3] {
			if !strings.HasPrefix(line, "#") {
				t.Errorf("%s.txt line %d is not a header comment: %q", name, i+1, line)
			}
		}
		for i, line := range lines {
			if strings.HasPrefix(line, "#") {
				continue
			}
			if strings.TrimSpace(line) != line {
				t.Errorf("%s.txt line %d has edge whitespace an editor could eat, quote it: %q", name, i+1, line)
			}
		}
	}
}

// The packs are dead weight unless step 2 names them: the measured failure was an agent picking inputs by
// hand while a deterministic list sat unread next to the skill.
func TestTestStrategySkillPointsAtTheInputPacks(t *testing.T) {
	data, err := fs.ReadFile(Skills(), "test-strategy/SKILL.md")
	if err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	body := string(data)
	for _, want := range []string{
		"`assets/inputs/`",
		"assets/inputs/read.mjs",
		"`assets/inputs/inputs.go.txt`",
		"do not read packs yourself",
		"two paths that disagree is a defect",
		"`go test -race -count=20 -timeout 60s`",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("SKILL.md does not say %q", want)
		}
	}
}
