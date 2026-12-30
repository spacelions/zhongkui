// Package e2e_test runs the compiled zk against the scripts in testdata.
//
// TestMain builds the real zk once, from ./cmd/zk, and TestScripts runs
// every testdata/*.txtar file with testscript, each in its own temporary
// directory and with that zk first on PATH. The first line of each script
// names the acceptance criterion it proves, as
// "# SPA-<number> AC<n>: <text>". testscript has no check for an exact exit
// code, so the exitcode command adds one: exitcode 2 zk nosuch.
//
// zk verify runs the declared commands through nix, so every script that
// declares a command runs fakenix, which puts a fake nix first on PATH,
// and no script runs the real one. A script that declares lint also runs
// fakelint for a fake golangci-lint: inside the dev shell, where the tests
// run, the real one is on PATH too. The fakes themselves are in
// internal/testutil.
//
//	fakenix                   check zk's arguments and run the command
//	fakenix fail [file]       fail to enter the dev shell, printing file
//	fakenix broken            fail to start
//	fakenix breaking          run once, then fail to start
//	fakelint                  report what LINT_STDOUT and the others say
//
// These fakes, the hooks that gatehook renders, and every program that a
// script makes runnable are written so that a process another script starts
// meanwhile cannot hold them open for writing, which would make Linux refuse
// to run them. A script makes a program with program, never with chmod:
//
//	program FILE...           write each file again as a new program
//
// No script reaches GitHub or Linear. Each gets a fake GitHub of its own, at
// GITHUB_API_URL, which answers each request with 201 Created, and a fake
// Linear, at LINEAR_API_URL, which answers each with 200 and the user Ada
// Lovelace. Both record every request, and the github and linear commands
// change their answers in the same way:
//
//	github respond 403 '{"message": "..."}'  answer so from now on
//	github respond-once 401 '{...}'  answer so to the next request only
//	github redirect 301 URL '{...}'  answer so from now on, with URL as
//	                                 the Location
//	github requests  print the requests received since the last time
//	github stop      shut the fake down, so connecting to it fails
//
// linear answers FILE... also queues the content of each file as the answer,
// with status 200, to one of the next requests, in turn. And
//
//	linear on TEXT FILE [STATUS]  answer so to each request that holds TEXT
//	linear header NAME VALUE      send this header from now on, "" for none
//	linear hold                   keep the answers back from now on
//	linear release                let them go
//	linear wait N                 wait for N requests since the last printed
//
// all of which github takes too. store prints every row of every table of zk's
// database below $WORK/home, or nothing when there is none, and sql FILE runs
// the statements in FILE on it. store wait REGEXP... prints it once it matches
// each expression: a script waits for what the service writes, and never by the
// clock. waitlog N REGEXP waits until the service log matches REGEXP at least
// N times. TestScriptsNeverSleep fails on a script that runs sleep.
//
// No script runs the machine's own launchctl, which would start a real agent.
// A fake one sits next to zk: it runs what zk dashboard has it run, with the
// environment of the agent's file and what the fakes need, starts it again when
// it ends, and notes its arguments in $WORK/launchctl.log. A script's agent is
// stopped when the script ends. $ZK_VERSION is the version of the zk on PATH,
// and $ZK_NEXT another zk, of the version (devel), as a later one would be.
//
// github requests prints each request's method, path and Authorization
// header and its JSON body, indented with the keys sorted, for cmp to
// compare whole. testscript passes no outside variables to the scripts, so
// CI's own GITHUB_* variables and your own LINEAR_API_KEY never reach them.
//
// No script runs the machine's own gh, which holds a real login. A fake gh
// sits next to zk, first on every script's PATH: it notes its arguments and
// GH_HOST in $WORK/gh.log and prints FAKE_GH_TOKEN for a host in
// FAKE_GH_HOSTS, or else fails as gh does without a login. With several
// tokens in FAKE_GH_TOKEN, each call prints the next one.
//
// No script reaches the machine's keychain. A fake security sits next to zk
// too: it keeps each entry as a file in $WORK/keychain and notes its
// arguments, never a key, in $WORK/security.log.
//
// No script launches the real agy reviewer. A fake agy sits next to zk too: it
// notes its arguments in $WORK/agy.log and drives the real gate hook on
// scripted steps with agy's fail-open semantics when FAKE_AGY_STEPS is set.
// The gatehook command renders real hook scripts and prints or validates
// versioned result form schemas.
//
// Each script also gets copies of the repository's hk.pkl and, as
// zhongkui.toml, of its .zhongkui/config.toml in $WORK, so that the titles
// scripts run the real check through hk, and the scan scripts the real
// security commands. Reading them here makes go test run the scripts again
// when one changes, instead of using a cached result.
//
// When GOCOVERDIR is set, as in CI, zk is built with coverage. testscript
// runs the scripts in parallel, and parallel processes writing coverage to
// one directory can collide, so each script gets a directory of its own.
// After the scripts finish, TestMain merges those directories into
// GOCOVERDIR with go tool covdata, where CI merges them with the unit
// tests' coverage. Without GOCOVERDIR, zk is built without coverage, since
// a coverage build would warn on stderr.
package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/ai/agy"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/testutil"
)

var (
	// binDir holds the zk binary that the scripts run, and the fake gh,
	// security and launchctl.
	binDir string
	// version is that of the zk in binDir.
	version string
	// coverStage holds one coverage directory per script; it is empty when
	// GOCOVERDIR is not set.
	coverStage string
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	coverDir, err := coverageDir()
	if err != nil {
		report("reading GOCOVERDIR:", err)
		return 1
	}
	tmp, err := os.MkdirTemp("", "zk-e2e-")
	if err != nil {
		report("creating a temporary directory:", err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(tmp); err != nil {
			report("removing the temporary directory:", err)
		}
	}()
	binDir = filepath.Join(tmp, "bin")
	if err := builds(binDir, coverDir != ""); err != nil {
		report("building zk:", err)
		return 1
	}
	for name, script := range map[string]string{
		"gh":        testutil.FakeGh,
		"security":  testutil.FakeSecurity,
		"launchctl": testutil.FakeLaunchctl,
		"agy":       testutil.FakeAgy,
	} {
		path := filepath.Join(binDir, name)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			report("writing the fake "+name+":", err)
			return 1
		}
	}
	if err := os.Setenv("PATH",
		binDir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		report("updating PATH:", err)
		return 1
	}
	if coverDir != "" {
		coverStage = filepath.Join(tmp, "cover")
		if err := os.Mkdir(coverStage, 0o700); err != nil {
			report("creating the coverage directory:", err)
			return 1
		}
	}
	code := m.Run()
	if coverDir != "" {
		if err := mergeCoverage(coverStage, coverDir); err != nil {
			report("merging coverage:", err)
			return 1
		}
	}
	return code
}

// coverageDir returns GOCOVERDIR as an absolute path, since the scripts run
// in other directories, or "" when it is not set.
func coverageDir() (string, error) {
	dir := os.Getenv("GOCOVERDIR")
	if dir == "" {
		return "", nil
	}
	return filepath.Abs(dir)
}

// builds compiles zk into dir, and a second one, without the commit in its
// version, into dir/next, and reads the first one's version.
func builds(dir string, cover bool) error {
	err := build(filepath.Join(dir, "zk"), cover)
	if err == nil {
		err = build(filepath.Join(dir, "next", "zk"), cover, "-buildvcs=false")
	}
	if err != nil {
		return err
	}
	out, err := exec.CommandContext(context.Background(),
		filepath.Join(dir, "zk"), "--version").Output()
	version = strings.TrimPrefix(strings.TrimSpace(string(out)),
		"zk version ")
	return err
}

// build compiles zk into the file path, with coverage when cover is set.
func build(path string, cover bool, flags ...string) error {
	args := append([]string{"build", "-o", path}, flags...)
	if cover {
		args = append(args, "-cover",
			"-coverpkg=github.com/spacelions/zhongkui/...")
	}
	args = append(args, "github.com/spacelions/zhongkui/cmd/zk")
	return gocmd(args...)
}

// mergeCoverage merges the scripts' coverage directories in stage into out.
// Scripts that never ran zk leave their directory empty.
func mergeCoverage(stage, out string) error {
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	var inputs []string
	for _, entry := range entries {
		dir := filepath.Join(stage, entry.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(files) > 0 {
			inputs = append(inputs, dir)
		}
	}
	if len(inputs) == 0 {
		return nil
	}
	return gocmd("tool", "covdata", "merge",
		"-i="+strings.Join(inputs, ","), "-o="+out)
}

// gocmd runs the go command, sending its output to stderr. go build asks git
// for the version, so it must not inherit git's settings for a repository.
func gocmd(args ...string) error {
	env, err := testutil.WithoutRepoEnv(context.Background())
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(context.Background(), "go", args...)
	cmd.Env = env
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// report writes a setup failure to stderr; TestMain has no *testing.T.
func report(what string, err error) {
	_, _ = fmt.Fprintln(os.Stderr, what, err)
}

func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir:   "testdata",
		Setup: setup,
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"exitcode": exitCode,
			"fakelint": fakeLint,
			"fakenix":  fakeNix,
			"gatehook": gateHook,
			"program":  program,
			"github":   apiCommand("github"),
			"linear":   apiCommand("linear"),
			"sql":      runSQL,
			"store":    printStore,
			"waitlog":  waitLog,
		},
	})
}

// setup puts zk and the fake programs first on PATH, starts the script's
// fake GitHub and Linear and, when coverage is on, gives the script a coverage
// directory of its own.
func setup(env *testscript.Env) error {
	env.Setenv("PATH",
		binDir+string(os.PathListSeparator)+env.Getenv("PATH"))
	// Scripts make commits in throwaway repositories: give git an identity,
	// and keep the machine's git settings out.
	for name, value := range map[string]string{
		"GIT_AUTHOR_NAME":     "zk test",
		"GIT_AUTHOR_EMAIL":    "zk@example.invalid",
		"GIT_COMMITTER_NAME":  "zk test",
		"GIT_COMMITTER_EMAIL": "zk@example.invalid",
		"GIT_CONFIG_NOSYSTEM": "1",
		// Never find a repository above the script's directory.
		"GIT_CEILING_DIRECTORIES": filepath.Dir(env.WorkDir),
	} {
		env.Setenv(name, value)
	}
	startFakeAPI(env, "github", "GITHUB_API_URL", http.StatusCreated, "{}")
	startFakeAPI(env, "linear", "LINEAR_API_URL", http.StatusOK,
		`{"data":{"viewer":{"name":"Ada Lovelace"}}}`)
	env.Setenv("ZK_VERSION", version)
	env.Setenv("ZK_NEXT", filepath.Join(binDir, "next", "zk"))
	// Deferred after the fake APIs, so it runs before they close.
	env.Defer(func() { stopAgent(env.T(), env.WorkDir) })
	if err := copyRepoFiles(env.WorkDir); err != nil {
		return err
	}
	if coverStage == "" {
		return nil
	}
	dir, err := os.MkdirTemp(coverStage, "script-")
	if err != nil {
		return err
	}
	env.Setenv("GOCOVERDIR", dir)
	return nil
}

// stopAgent stops what the fake launchctl runs for the script in work.
func stopAgent(t testscript.T, work string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for {
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, "launchctl"),
			"bootout", fmt.Sprintf("gui/%d/com.spacelions.zk", os.Getuid()))
		cmd.Env = append(os.Environ(), "WORK="+work)
		out, err := cmd.CombinedOutput()
		exit, ok := errors.AsType[*exec.ExitError](err)
		switch {
		case ok && exit.ExitCode() == 3:
			return
		case ctx.Err() != nil || !ok || exit.ExitCode() != 36:
			t.Log("stopping the agent:", string(out), err)
			t.FailNow()
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// copyRepoFiles copies the repository's files that scripts run for real
// into the script's directory.
func copyRepoFiles(dir string) error {
	for path, name := range map[string]string{
		"hk.pkl":                "hk.pkl",
		".zhongkui/config.toml": "zhongkui.toml",
	} {
		data, err := os.ReadFile(filepath.Join("..", path))
		if err != nil {
			return err
		}
		err = os.WriteFile(filepath.Join(dir, name), data, 0o600)
		if err != nil {
			return err
		}
	}
	return nil
}

// exitCode runs a program and checks its exit code, keeping its stdout and
// stderr for the next commands: exitcode 2 zk nosuch.
func exitCode(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("exitcode does not support !; give the expected code")
	}
	if len(args) < 2 {
		ts.Fatalf("usage: exitcode code program [args...]")
	}
	want, err := strconv.Atoi(args[0])
	ts.Check(err)
	got := 0
	if err := ts.Exec(args[1], args[2:]...); err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			ts.Fatalf("running %s: %v", args[1], err)
		}
		got = exit.ExitCode()
	}
	if got != want {
		ts.Fatalf("%s exited with %d, want %d", args[1], got, want)
	}
}

// fakeAPI is one of a script's fake APIs.
type fakeAPI struct {
	api    *testutil.FakeAPI
	server *httptest.Server
}

// fakeAPIKey is the key of a script's fakeAPI in its values.
type fakeAPIKey struct{ name string }

// startFakeAPI starts a fake API for the script, which answers with status
// and body, puts its address in variable, and keeps it for the command name.
func startFakeAPI(
	env *testscript.Env, name, variable string, status int, body string,
) {
	api := testutil.NewFakeAPI(status, body)
	server := httptest.NewServer(api)
	env.Defer(server.Close)
	env.Setenv(variable, server.URL)
	env.Defer(api.Release)
	env.Values[fakeAPIKey{name}] = fakeAPI{api: api, server: server}
}

// apiCommand is the command that controls the script's fake API name: name
// respond, name respond-once, name redirect, name answers, name requests or
// name stop.
func apiCommand(name string) func(*testscript.TestScript, bool, []string) {
	return func(ts *testscript.TestScript, neg bool, args []string) {
		if neg {
			ts.Fatalf("%s does not support !", name)
		}
		fake, ok := ts.Value(fakeAPIKey{name}).(fakeAPI)
		if !ok {
			ts.Fatalf("the script has no fake %s", name)
		}
		if !steer(ts, fake.api, args) {
			control(ts, name, fake, args)
		}
	}
}

// steer does what args ask of api when it is about matching, headers, holding
// or waiting, and reports whether it was.
func steer(
	ts *testscript.TestScript, api *testutil.FakeAPI, args []string,
) bool {
	switch {
	case (len(args) == 3 || len(args) == 4) && args[0] == "on":
		status := http.StatusOK
		if len(args) == 4 {
			var err error
			status, err = strconv.Atoi(args[3])
			ts.Check(err)
		}
		api.On(args[1], status, ts.ReadFile(args[2]))
	case len(args) == 3 && args[0] == "header":
		api.Header(args[1], args[2])
	case len(args) == 1 && args[0] == "hold":
		api.Hold()
	case len(args) == 1 && args[0] == "release":
		api.Release()
	case len(args) == 2 && args[0] == "wait":
		count, err := strconv.Atoi(args[1])
		ts.Check(err)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if !api.Wait(ctx, count) {
			ts.Fatalf("%s requests did not come", args[1])
		}
	default:
		return false
	}
	return true
}

// control does what args ask of fake, the script's fake API name.
func control(
	ts *testscript.TestScript, name string, fake fakeAPI, args []string,
) {
	switch {
	case len(args) == 3 && (args[0] == "respond" || args[0] == "respond-once"):
		status, err := strconv.Atoi(args[1])
		ts.Check(err)
		respond := fake.api.Respond
		if args[0] == "respond-once" {
			respond = fake.api.RespondOnce
		}
		respond(status, args[2])
	case len(args) == 4 && args[0] == "redirect":
		status, err := strconv.Atoi(args[1])
		ts.Check(err)
		fake.api.Redirect(status, args[2], args[3])
	case len(args) > 1 && args[0] == "answers":
		for _, file := range args[1:] {
			fake.api.RespondOnce(http.StatusOK, ts.ReadFile(file))
		}
	case len(args) == 1 && args[0] == "requests":
		// Always set stdout, even to nothing.
		out := ts.Stdout()
		for _, r := range fake.api.Take() {
			_, err := io.WriteString(out, r.String())
			ts.Check(err)
		}
	case len(args) == 1 && args[0] == "stop":
		fake.server.Close()
	default:
		ts.Fatalf("usage: %[1]s respond|respond-once status body | "+
			"%[1]s redirect status location body | "+
			"%[1]s answers file... | %[1]s requests | %[1]s stop", name)
	}
}

// gateHook exercises the real hook renderer and versioned form schema or
// validator from testscript.
func gateHook(ts *testscript.TestScript, neg bool, args []string) {
	if len(args) == 0 {
		ts.Fatalf("usage: gatehook render|schema|validate ...")
	}
	switch args[0] {
	case "render":
		if neg || len(args) != 4 {
			ts.Fatalf("usage: gatehook render out-hook zk-path policy-path")
		}
		outPath := ts.MkAbs(args[1])
		runDir := filepath.Dir(outPath)
		prog, err := ai.NewRegistry(agy.New()).Prepare(ai.Assignment{
			Vendor:       "gemini",
			Model:        "model",
			Instructions: "review",
			RunDir:       runDir,
			WorkDir:      runDir,
			Home:         ts.MkAbs("home"),
			Gate: []string{
				ts.MkAbs(args[2]), "dashboard", "gate", ts.MkAbs(args[3]),
			},
			Form: []byte("{}"),
		})
		ts.Check(err)
		var hook []byte
		for _, f := range prog.Files {
			if f.Executable {
				if hook != nil {
					ts.Fatalf("Program returned more than one runnable file")
				}
				hook = f.Data
			}
		}
		if hook == nil {
			ts.Fatalf("Program returned no runnable file")
		}
		ts.Check(testutil.WriteProgram(outPath, hook, 0o700))
	case "schema":
		if len(args) != 3 {
			ts.Fatalf("usage: [!] gatehook schema form version")
		}
		ver, err := strconv.Atoi(args[2])
		ts.Check(err)
		schema, err := form.Schema(args[1], ver)
		if neg {
			if err == nil {
				ts.Fatalf("FormSchema(%q, %d) unexpectedly succeeded",
					args[1], ver)
			}
			return
		}
		ts.Check(err)
		_, err = ts.Stdout().Write(append(schema, '\n'))
		ts.Check(err)
	case "validate":
		if len(args) != 3 {
			ts.Fatalf("usage: [!] gatehook validate policy-json result-json")
		}
		var policy runner.GatePolicy
		ts.Check(json.Unmarshal([]byte(ts.ReadFile(args[1])), &policy))
		_, err := form.Validate(policy.Form, []byte(ts.ReadFile(args[2])))
		if neg && err == nil {
			ts.Fatalf("ValidateForm unexpectedly accepted %s", args[2])
		}
		if !neg && err != nil {
			ts.Fatalf("ValidateForm rejected %s: %v", args[2], err)
		}
	default:
		ts.Fatalf("unknown gatehook subcommand %q", args[0])
	}
}
