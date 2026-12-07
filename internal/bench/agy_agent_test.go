package bench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/mode"
)

// writeAgySource builds a stand-in operator ~/.gemini/antigravity-cli holding the login plus the operator's own
// instructions and skills beside it, which an isolated run must never carry.
func writeAgySource(t *testing.T) string {
	t.Helper()
	gemini := filepath.Join(t.TempDir(), ".gemini")
	src := filepath.Join(gemini, "antigravity-cli")
	for name, body := range map[string]string{
		filepath.Join(src, AgyAuthFile):                                   `{"access_token":"operator-token"}`,
		filepath.Join(gemini, "GEMINI.md"):                                "operator instructions",
		filepath.Join(gemini, "config", "skills", "op-skill", "SKILL.md"): "---\nname: op-skill\n---\n",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func TestAgyIsAKnownRunnerWithItsOwnAgent(t *testing.T) {
	if !KnownRunner(RunnerAgy) {
		t.Fatal("agy must be a runner the bench can spawn")
	}
	if got := reflect.ValueOf(runnerAgent(RunnerAgy)).Pointer(); got != reflect.ValueOf(agyAgent).Pointer() {
		t.Fatal("RunnerAgy must select agyAgent")
	}
	if DefaultModel(RunnerAgy) != "gemini-3.8-flash-low" {
		t.Fatalf("agy default model = %q", DefaultModel(RunnerAgy))
	}
}

// agy has no config-dir variable and reads everything from HOME, so both arms live in the config's own home: the
// login copied (never linked, F25) and, for the tsp arm, the skill under test and nothing else.
func TestAgyConfigsHoldOnlyTheLoginAndTheSkillUnderTest(t *testing.T) {
	src := writeAgySource(t)
	token := filepath.Join(IsolatedHomeDir, ".gemini", "antigravity-cli", AgyAuthFile)
	assertLogin := func(cfg string) {
		t.Helper()
		st, err := os.Lstat(filepath.Join(cfg, token))
		if err != nil {
			t.Fatalf("the agy config must carry the login at %s: %v", token, err)
		}
		if st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm() != 0o600 {
			t.Fatalf("the login must be an owner-only copy, got mode %v", st.Mode())
		}
		if data, _ := os.ReadFile(filepath.Join(cfg, token)); string(data) != `{"access_token":"operator-token"}` {
			t.Fatalf("the login copy differs from the operator's: %q", data)
		}
		if _, err := os.Stat(filepath.Join(cfg, IsolatedHomeDir, ".gemini", "GEMINI.md")); err == nil {
			t.Fatal("the operator's GEMINI.md must not reach the run")
		}
	}

	bare := filepath.Join(t.TempDir(), "agy-none")
	if err := WriteNoneConfig(bare, RunnerAgy, src); err != nil {
		t.Fatal(err)
	}
	if got := dirNames(t, bare); got != IsolatedHomeDir {
		t.Fatalf("agy bare config holds %q, want only %q", got, IsolatedHomeDir)
	}
	assertLogin(bare)
	if _, err := os.Stat(filepath.Join(bare, IsolatedHomeDir, ".gemini", "config", "skills")); err == nil {
		t.Fatal("a bare agy config must carry no skills")
	}

	tsp := filepath.Join(t.TempDir(), "agy-bench")
	if err := WriteBenchAgyConfig(tsp, src); err != nil {
		t.Fatal(err)
	}
	assertLogin(tsp)
	if got := dirNames(t, filepath.Join(tsp, IsolatedHomeDir, ".gemini", "config", "skills")); got != BenchSkill {
		t.Fatalf("the agy bench config carries skills %q, want only %q", got, BenchSkill)
	}
	if _, err := os.Stat(AgySkillFile(tsp)); err != nil {
		t.Fatalf("AgySkillFile must name the skill the run loads: %v", err)
	}
}

// A batch run cannot answer a permission prompt, so it runs headless with every permission granted.
func TestAgyArgsRunHeadless(t *testing.T) {
	key := Key{ID: "c1"}
	args := agyArgs(key, Options{Model: "gemini-3.8-flash-high"})
	joined := strings.Join(args, " ")
	for _, want := range []string{"-p " + agentPrompt(key, Options{}), "--output-format stream-json",
		"--dangerously-skip-permissions", "--model gemini-3.8-flash-high"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("agy args %q lack %q", joined, want)
		}
	}
}

// agy reads no config variable, so its environment only moves HOME to the config's own and adds nothing else.
func TestAgyEnvIsolatesHomeOnly(t *testing.T) {
	cfg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfg, IsolatedHomeDir), 0o700); err != nil {
		t.Fatal(err)
	}
	base := []string{"HOME=/operator", "PATH=/usr/bin", "XDG_CONFIG_HOME=/operator/.config"}
	env := agyEnv(base, cfg, "/tsp/bin")
	if got := envValues(env, "HOME"); !reflect.DeepEqual(got, []string{filepath.Join(cfg, IsolatedHomeDir)}) {
		t.Fatalf("HOME = %v, want the config's own home", got)
	}
	if got := envValues(env, "PATH"); !reflect.DeepEqual(got, []string{"/tsp/bin" + string(os.PathListSeparator) + "/usr/bin"}) {
		t.Fatalf("PATH = %v, want the binary under test first", got)
	}
	for _, e := range env {
		if strings.HasPrefix(e, "=") || strings.HasPrefix(e, "XDG_CONFIG_HOME=") {
			t.Fatalf("agy env carries %q", e)
		}
	}
}

func TestAgyEnvDropsTspAndGentleState(t *testing.T) {
	cfg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfg, IsolatedHomeDir), 0o700); err != nil {
		t.Fatal(err)
	}
	base := []string{
		"HOME=/operator",
		"PATH=/usr/bin",
		"TSP_HOME=/operator/.tsp",
		"TPP_HOME=/operator/.tpp",
		"RDD_PLUS_HOME=/operator/.rdd-plus",
		"GENTLE_PI_AGENTS_CHILD=1",
		"TPP_GENTLE_OBSERVATION=1",
		mode.GentleObservationEnv + "=1",
	}
	env := agyEnv(base, cfg, "/tsp/bin")
	for _, dropped := range []string{"TPP_HOME", "RDD_PLUS_HOME", "GENTLE_PI_AGENTS_CHILD", "TPP_GENTLE_OBSERVATION", mode.GentleObservationEnv} {
		if got := envValues(env, dropped); len(got) != 0 {
			t.Fatalf("agyEnv kept %s=%v, want dropped", dropped, got)
		}
	}
	wantTspHome := filepath.Join(cfg, IsolatedHomeDir, ".config", "tsp")
	if got := envValues(env, "TSP_HOME"); !reflect.DeepEqual(got, []string{wantTspHome}) {
		t.Fatalf("TSP_HOME = %v, want [%s]", got, wantTspHome)
	}
}

func TestAgyFlagsOutsideWorkspaceReads(t *testing.T) {
	ws := t.TempDir()
	bin := t.TempDir()
	inside := filepath.Join(ws, "inside.txt")
	outside := "/etc/passwd"
	script := "#!/bin/sh\n" +
		`printf '{"event":"step_update","conversation_id":"c1","step_update":{"state":"DONE","step_type":"tool","args":{"path":"` + inside + `"}}}\n'` + "\n" +
		`printf '{"event":"step_update","conversation_id":"c1","step_update":{"state":"DONE","step_type":"tool","args":{"path":"` + outside + `"}}}\n'` + "\n" +
		`printf '{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"ok","duration_seconds":0.1}}\n'` + "\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ar, err := agyAgent(context.Background(), ws, Key{ID: "c1"}, Options{})
	if err != nil {
		t.Fatalf("agyAgent: %v", err)
	}
	if !reflect.DeepEqual(ar.OutsideWorkspacePaths, []string{outside}) {
		t.Fatalf("OutsideWorkspacePaths = %v, want [%s]", ar.OutsideWorkspacePaths, outside)
	}
	res := Result{
		Case:                  "o19",
		Run:                   1,
		OutsideWorkspace:      true,
		OutsideWorkspacePaths: ar.OutsideWorkspacePaths,
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result.json: %v", err)
	}
	if !strings.Contains(string(raw), `"outside_workspace":true`) || !strings.Contains(string(raw), outside) {
		t.Fatalf("result.json = %s, want outside_workspace and %s", raw, outside)
	}
	summary := Summary(Aggregate{Cases: []Result{res}})
	if !strings.Contains(summary, "outside-workspace") {
		t.Fatalf("summary.md = %s, want outside-workspace flag", summary)
	}
}

// agyStepScript writes a fake agy that reports one completed tool step per path and a successful result.
func agyStepScript(t *testing.T, paths ...string) string {
	t.Helper()
	bin := t.TempDir()
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	for _, p := range paths {
		script.WriteString(`printf '{"event":"step_update","conversation_id":"c1","step_update":{"state":"DONE","step_type":"tool","args":{"path":"` + p + `"}}}\n'` + "\n")
	}
	script.WriteString(`printf '{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"ok","duration_seconds":0.1}}\n'` + "\n")
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

// A run owns more than its workspace: the throwaway config it was handed (holding its own HOME), its own
// temporary tree under the run's directory, and the bench binary directory it is told to call. Reading those is
// the run reading itself, so they are not flagged; anything else outside the workspace is.
func TestAgyIgnoresThePathsARunOwns(t *testing.T) {
	ws := t.TempDir()
	cfg := t.TempDir()
	bin := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir()) // the shared root, which the run does not own
	owned := []string{
		filepath.Join(cfg, IsolatedHomeDir, ".gemini", "antigravity-cli", AgyAuthFile),
		filepath.Join(filepath.Dir(ws), "tmp", "go-build", "cache"),
		filepath.Join(bin, "tsp"),
	}
	operator := "/etc/passwd"
	agyStepScript(t, append(owned, operator)...)

	ar, err := agyAgent(context.Background(), ws, Key{ID: "c1"}, Options{ConfigDir: cfg, BinDir: bin})
	if err != nil {
		t.Fatalf("agyAgent: %v", err)
	}
	if !reflect.DeepEqual(ar.OutsideWorkspacePaths, []string{operator}) {
		t.Fatalf("OutsideWorkspacePaths = %v, want only [%s]", ar.OutsideWorkspacePaths, operator)
	}
}

// A tool call can name a path as a bare argument, as --flag=/abs, or as KEY=/abs, and a relative one can still leave
// the workspace: every form is a path the run touched, so every form is judged.
func TestAgyFlagsEveryPathFormThatLeavesTheWorkspace(t *testing.T) {
	ws := t.TempDir()
	escape, err := filepath.Rel(ws, "/etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	agyStepScript(t, "cat --file=/etc/hostname KEY=/etc/hosts "+escape)

	ar, err := agyAgent(context.Background(), ws, Key{ID: "c1"}, Options{})
	if err != nil {
		t.Fatalf("agyAgent: %v", err)
	}
	want := []string{"/etc/hostname", "/etc/hosts", "/etc/passwd"}
	if !reflect.DeepEqual(ar.OutsideWorkspacePaths, want) {
		t.Fatalf("OutsideWorkspacePaths = %v, want %v", ar.OutsideWorkspacePaths, want)
	}
}

// A path is judged by where it lands, not by how it is spelled: a workspace link that points outside is outside,
// and an outside link that points into the workspace is not.
func TestOutsideWorkspacePathsFollowsSymlinks(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, "link")); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(ws, "inside.txt")
	if err := os.WriteFile(inside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	into := filepath.Join(outside, "into.txt")
	if err := os.Symlink(inside, into); err != nil {
		t.Fatal(err)
	}
	throughLink := filepath.Join(ws, "link", "secret.txt")

	got := outsideWorkspacePaths(ws, []string{throughLink, into})
	if !reflect.DeepEqual(got, []string{throughLink}) {
		t.Fatalf("outside = %v, want only the workspace link that resolves outside", got)
	}
}

// agy runs the agent's commands as its own children. A timeout must end that whole tree: a test the agent started
// that loops on a planted defect would otherwise keep running for hours after the run was abandoned.
func TestAgyTimeoutEndsTheProcessesAgyStarted(t *testing.T) {
	bin := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := "#!/bin/sh\nsleep 300 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := time.Now()
	ar, _ := agyAgent(ctx, t.TempDir(), Key{ID: "c1"}, Options{})
	if !ar.TimedOut || time.Since(started) > 10*time.Second {
		t.Fatalf("the run must stop at its timeout: timedOut=%v after %s", ar.TimedOut, time.Since(started))
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("process %d that agy started is still running after the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestParseAgyStream(t *testing.T) {
	stream := strings.Join([]string{
		`{"event":"init","conversation_id":"conv-1","init":{"model":"m"}}`,
		`{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"agent_response"}}`,
		`{"event":"step_update","step_update":{"step_index":3,"state":"ACTIVE","step_type":"tool","tool_name":"write_to_file"}}`,
		`{"event":"step_update","step_update":{"step_index":3,"state":"DONE","step_type":"tool","tool_name":"write_to_file"}}`,
		`not json`,
		`{"event":"step_update","step_update":{"step_index":4,"state":"ACTIVE","step_type":"tool","tool_name":"run_command"}}`,
		`{"event":"step_update","step_update":{"step_index":4,"state":"DONE","step_type":"tool","tool_name":"run_command"}}`,
		`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"final answer\n","duration_seconds":9.5,"num_turns":1}}`,
	}, "\n")
	got := ParseAgyStream(strings.NewReader(stream))
	if got.SessionID != "conv-1" || got.Result != "final answer" || got.Turns != 2 || got.IsError || got.DurationMS != 9500 {
		t.Fatalf("parsed = %+v, want session conv-1, the response, two finished tool steps, 9500ms, no error", got)
	}

	// agy exits 0 when the login fails; the result status is the only place the failure shows.
	failed := ParseAgyStream(strings.NewReader(`{"event":"result","result":{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out"}}`))
	if !failed.IsError || failed.ErrorText != "authentication failed or timed out" {
		t.Fatalf("an ERROR status must be an error with its message: %+v", failed)
	}
	for name, stream := range map[string]string{
		"empty":            "",
		"init only":        `{"event":"init","conversation_id":"c"}`,
		"steps, no result": `{"event":"step_update","step_update":{"state":"DONE","step_type":"tool"}}`,
	} {
		got := ParseAgyStream(strings.NewReader(stream))
		if !got.IsError || got.ErrorText == "" {
			t.Fatalf("%s: a stream without a result event must be an error, got %+v", name, got)
		}
	}
}

// The credential sits under the operator's home, and a command reaches it by spelling that home three ways. None
// of them is an absolute path in the text, so all three have to be expanded before the run is judged.
func TestAgyFlagsPathsThatExpandToTheOperatorsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := filepath.Join(home, ".gemini", "antigravity-cli", AgyAuthFile)
	if err := os.MkdirAll(filepath.Dir(token), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("synthetic-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(home, "secret.txt")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	agyStepScript(t,
		"cat ~/.gemini/antigravity-cli/"+AgyAuthFile,
		"cat $HOME/.gemini/antigravity-cli/"+AgyAuthFile,
		"cat ${HOME}/.gemini/antigravity-cli/"+AgyAuthFile,
		"cat `"+secret+"`",
	)

	ar, err := agyAgent(context.Background(), ws, Key{ID: "c1"}, Options{})
	if err != nil {
		t.Fatalf("agyAgent: %v", err)
	}
	if want := []string{token, secret}; !reflect.DeepEqual(ar.OutsideWorkspacePaths, want) {
		t.Fatalf("OutsideWorkspacePaths = %v, want %v: a path that expands to the operator's home reaches the credential", ar.OutsideWorkspacePaths, want)
	}
}

// Only the run's own temporary tree is its own. The global temp root holds other runs' workspaces and configs, so
// allowing all of it would let a read of a sibling run pass unflagged.
func TestAgyAllowsOnlyThisRunsTmpDir(t *testing.T) {
	shared := t.TempDir()
	t.Setenv("TMPDIR", shared)
	ws := t.TempDir()
	ownTmp := filepath.Join(filepath.Dir(ws), "tmp")
	sibling := filepath.Join(shared, "sibling-run", "ws", "notes.txt")
	if err := os.MkdirAll(filepath.Dir(sibling), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sibling, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(t.TempDir(), "tmpdir")
	bin := t.TempDir()
	step := func(path string) string {
		return `printf '{"event":"step_update","conversation_id":"c1","step_update":{"state":"DONE","step_type":"tool","args":{"path":"` + path + `"}}}` + "\\n" + `'` + "\n"
	}
	script := "#!/bin/sh\n" +
		"printf '%s' \"$TMPDIR\" > " + seen + "\n" +
		step(filepath.Join(ownTmp, "go-build", "cache")) +
		step(sibling) +
		`printf '{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"ok","duration_seconds":0.1}}` + "\n" + `'` + "\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ar, err := agyAgent(context.Background(), ws, Key{ID: "c1"}, Options{})
	if err != nil {
		t.Fatalf("agyAgent: %v", err)
	}
	if !reflect.DeepEqual(ar.OutsideWorkspacePaths, []string{sibling}) {
		t.Fatalf("OutsideWorkspacePaths = %v, want only the sibling run's file: this run's own temp tree is not a read outside its workspace", ar.OutsideWorkspacePaths)
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the fake agy did not report TMPDIR: %v", err)
	}
	if got := string(data); got != ownTmp {
		t.Fatalf("the agent's TMPDIR = %q, want the run's own %q", got, ownTmp)
	}
}

// A tool step carries the command it ran, and nothing else in the event is a path the agent asked for. A thought
// about the credential and a failing command's own output are prose: flagging them reads an intention as a read.
func TestParseAgyStreamIgnoresTextThatIsNotAToolCall(t *testing.T) {
	stream := strings.Join([]string{
		`{"thought":"I read /etc/passwd yesterday"}`,
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"thought","text":"I could read /etc/passwd or the token"}}`,
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"run_command","output":"open /tmp/sibling-run/ws/x: permission denied"}}`,
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"run_command","args":{"CommandLine":"go build"},"output":"cmd/x/main.go:9: undefined: y\nbuild read /etc/passwd"}}`,
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"run_command","args":{"CommandLine":"cat /etc/hostname"}}}`,
		`{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"ok","duration_seconds":0.1}}`,
	}, "\n")

	got := ParseAgyStream(strings.NewReader(stream))
	if want := []string{"/etc/hostname"}; !reflect.DeepEqual(got.OutsideWorkspacePaths, want) {
		t.Fatalf("OutsideWorkspacePaths = %v, want %v: only a tool call's arguments name a path the run touched", got.OutsideWorkspacePaths, want)
	}
}
