package bench

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The OpenCode runner is selectable by name and defaults to the model the Pi arms run on, so a reading
// compares harnesses on one model rather than two models on one harness.
func TestOpenCodeIsAKnownRunnerWithItsOwnDefaultModel(t *testing.T) {
	if !KnownRunner(RunnerOpenCode) {
		t.Fatalf("%q must be a known runner", RunnerOpenCode)
	}
	if got := DefaultModel(RunnerOpenCode); got != "openai/gpt-6-luna" {
		t.Fatalf("DefaultModel(%q) = %q, want openai/gpt-6-luna", RunnerOpenCode, got)
	}
	if runnerAgent(RunnerOpenCode) == nil {
		t.Fatal("the opencode runner must have an agent")
	}
}

// One OpenCode step is one model response, the unit a Pi turn counts; the last text part is the answer and
// every step's cost adds up. A stream that reports an error or never produces a step is a failed run.
func TestParseOpenCodeStream(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"step_start","sessionID":"ses_1","part":{"type":"step-start"}}`,
		`{"type":"tool_use","sessionID":"ses_1","part":{"type":"tool","tool":"read","state":{"status":"completed"}}}`,
		`{"type":"step_finish","sessionID":"ses_1","part":{"type":"step-finish","reason":"tool-calls","cost":0.25,"tokens":{"input":10,"output":2}}}`,
		`not json`,
		`{"type":"step_start","sessionID":"ses_1","part":{"type":"step-start"}}`,
		`{"type":"text","sessionID":"ses_1","part":{"type":"text","text":"first"}}`,
		`{"type":"text","sessionID":"ses_1","part":{"type":"text","text":"final answer"}}`,
		`{"type":"step_finish","sessionID":"ses_1","part":{"type":"step-finish","reason":"stop","cost":0.5}}`,
	}, "\n")
	got := ParseOpenCodeStream(strings.NewReader(stream))
	if got.Result != "final answer" || got.Turns != 2 || got.CostUSD != 0.75 || got.SessionID != "ses_1" || got.IsError {
		t.Fatalf("parsed %+v, want result %q, 2 turns, cost 0.75, session ses_1, no error", got, "final answer")
	}

	failed := ParseOpenCodeStream(strings.NewReader(`{"type":"error","error":{"type":"provider.no-route","message":"Model unavailable: openai/x"}}`))
	if !failed.IsError || !strings.Contains(failed.ErrorText, "Model unavailable") {
		t.Fatalf("an error event must fail the run with its message, got %+v", failed)
	}
	if empty := ParseOpenCodeStream(strings.NewReader("")); !empty.IsError {
		t.Fatalf("a stream without a single step is a run that never happened, got %+v", empty)
	}
}

// The run is non-interactive, approves its own tool calls, keeps a private server, and prints JSON events.
func TestOpenCodeArgsRunNonInteractively(t *testing.T) {
	got := openCodeArgs(Key{}, Options{Model: "openai/gpt-6-luna"})
	want := []string{"run", "--standalone", "--auto", "--format", "json", "-m", "openai/gpt-6-luna", Prompt}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openCodeArgs = %q, want %q", got, want)
	}
}

// Every home-scoped directory OpenCode reads points inside the config's own home, so neither the operator's
// skills, plugins and MCP servers nor their sessions reach a run, and no update check runs mid-measurement.
func TestOpenCodeEnvIsolatesEveryHomeDirectory(t *testing.T) {
	cfg := t.TempDir()
	home := filepath.Join(cfg, IsolatedHomeDir)
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	env := openCodeEnv([]string{"HOME=/operator", "XDG_CONFIG_HOME=/operator/.config", "PATH=/usr/bin"}, cfg, "/tsp/bin")
	for key, want := range map[string]string{
		"HOME":                        home,
		"XDG_CONFIG_HOME":             filepath.Join(home, ".config"),
		"XDG_DATA_HOME":               filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":              filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME":              filepath.Join(home, ".cache"),
		"OPENCODE_DISABLE_AUTOUPDATE": "1",
		"PATH":                        "/tsp/bin" + string(os.PathListSeparator) + "/usr/bin",
	} {
		if got := envValues(env, key); len(got) != 1 || got[0] != want {
			t.Fatalf("%s = %q, want exactly [%q]", key, got, want)
		}
	}
}

// writeOpenCodeSource builds a stand-in operator data and cache directory: the login file, a database holding
// credentials next to private sessions, and the models cache, plus the operator's own skill, which no run
// may carry.
func writeOpenCodeSource(t *testing.T) (data, cache string) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is not installed")
	}
	root := t.TempDir()
	data, cache = filepath.Join(root, "data"), filepath.Join(root, "cache")
	for _, dir := range []string{data, cache} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(data, OpenCodeAuthFile):    `{"openai":{"type":"oauth","access":"operator-token"}}`,
		filepath.Join(cache, OpenCodeModelsFile): `{"openai":{"models":{"gpt-6-luna":{}}}}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sql := "CREATE TABLE `__drizzle_migrations` (`id` integer PRIMARY KEY, `hash` text NOT NULL);" +
		"CREATE TABLE `credential` (`id` text PRIMARY KEY, `label` text NOT NULL, `value` text NOT NULL);" +
		"CREATE TABLE `message` (`id` text PRIMARY KEY, `body` text);" +
		"CREATE TABLE `kv` (`key` text PRIMARY KEY, `value` text NOT NULL);" +
		"INSERT INTO kv VALUES ('models-dev:catalog','{\"opencode-go\":{}}'),('ui:last-session','private');" +
		"INSERT INTO __drizzle_migrations VALUES (1,'m1'),(2,'m2');" +
		"INSERT INTO credential VALUES ('c1','openai','secret-1'),('c2','opencode','secret-2');" +
		"INSERT INTO message VALUES ('m1','a private session');"
	if out, err := exec.Command("sqlite3", filepath.Join(data, OpenCodeDBFile), sql).CombinedOutput(); err != nil {
		t.Fatalf("seed source db: %v: %s", err, out)
	}
	return data, cache
}

func sqliteScalar(t *testing.T, db, query string) string {
	t.Helper()
	out, err := exec.Command("sqlite3", db, query).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", query, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A run carries the operator's login and nothing else of theirs: the credentials and the migration state are
// copied into a fresh database, the operator's sessions are not. The skill arm sees the embedded skills under
// its own config home; the bare arm sees none.
func TestOpenCodeConfigsCarryCredentialsAndOnlyTheEmbeddedSkills(t *testing.T) {
	data, cache := writeOpenCodeSource(t)
	for _, tc := range []struct {
		name   string
		skills bool
	}{{"bench", true}, {"none", false}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := filepath.Join(t.TempDir(), "opencode")
			if err := WriteOpenCodeConfig(cfg, data, cache, tc.skills); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(cfg, IsolatedHomeDir)
			db := filepath.Join(home, ".local", "share", "opencode", OpenCodeDBFile)
			if got := sqliteScalar(t, db, "select group_concat(id||'='||value, ',') from (select * from credential order by id)"); got != "c1=secret-1,c2=secret-2" {
				t.Fatalf("credentials = %q, want both operator credentials", got)
			}
			if got := sqliteScalar(t, db, "select count(*) from __drizzle_migrations"); got != "2" {
				t.Fatalf("migrations = %s, want 2 so OpenCode does not migrate over the copied schema", got)
			}
			if got := sqliteScalar(t, db, "select count(*) from message"); got != "0" {
				t.Fatalf("the operator's sessions leaked into the run: %s messages", got)
			}
			// OpenCode 2 routes a model only through the catalog it keeps in kv; any other kv row is the operator's.
			if got := sqliteScalar(t, db, "select group_concat(key, ',') from kv"); got != "models-dev:catalog" {
				t.Fatalf("kv rows = %q, want only the models catalog", got)
			}
			for _, rel := range []string{
				filepath.Join(".local", "share", "opencode", OpenCodeAuthFile),
				filepath.Join(".cache", "opencode", OpenCodeModelsFile),
			} {
				if st, err := os.Stat(filepath.Join(home, rel)); err != nil || st.Mode().Perm() != 0o600 {
					t.Fatalf("%s must be an owner-only copy: %v", rel, err)
				}
			}
			skill := filepath.Join(home, ".config", "opencode", "skills", "test-strategy", "SKILL.md")
			if _, err := os.Stat(skill); (err == nil) != tc.skills {
				t.Fatalf("skill present = %v, want %v", err == nil, tc.skills)
			}
		})
	}
}
