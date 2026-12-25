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
// No script reaches GitHub. Each gets a fake GitHub of its own, at
// GITHUB_API_URL, which records every request and answers each with 201
// Created until the github command says otherwise:
//
//	github respond 403 '{"message": "..."}'  answer so from now on
//	github respond-once 401 '{...}'  answer so to the next request only
//	github requests  print the requests received since the last time
//	github stop      shut the fake down, so connecting to it fails
//
// github requests prints each request's method, path and Authorization
// header and its JSON body, indented with the keys sorted, for cmp to
// compare whole. testscript passes no outside variables to the scripts, so
// CI's own GITHUB_* variables never reach them.
//
// No script runs the machine's own gh, which holds a real login. A fake gh
// sits next to zk, first on every script's PATH: it notes its arguments and
// GH_HOST in $WORK/gh.log and prints FAKE_GH_TOKEN for a host in
// FAKE_GH_HOSTS, or else fails as gh does without a login. With several
// tokens in FAKE_GH_TOKEN, each call prints the next one.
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

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/spacelions/zhongkui/internal/testutil"
)

var (
	// binDir holds the zk binary that the scripts run, and the fake gh.
	binDir string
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
	if err := build(binDir, coverDir != ""); err != nil {
		report("building zk:", err)
		return 1
	}
	gh := filepath.Join(binDir, "gh")
	if err := os.WriteFile(gh, []byte(testutil.FakeGh), 0o755); err != nil {
		report("writing the fake gh:", err)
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

// build compiles zk into dir, with coverage when cover is set.
func build(dir string, cover bool) error {
	args := []string{"build", "-o", filepath.Join(dir, "zk")}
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

// gocmd runs the go command, sending its output to stderr.
func gocmd(args ...string) error {
	cmd := exec.CommandContext(context.Background(), "go", args...)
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
			"github":   github,
		},
	})
}

// setup puts zk and the fake gh first on PATH, starts the script's fake
// GitHub and, when coverage is on, gives the script a coverage directory of
// its own.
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
	startGitHub(env)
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

// fakeGitHub is a script's fake GitHub.
type fakeGitHub struct {
	api    *testutil.FakeAPI
	server *httptest.Server
}

// fakeGitHubKey is the key of the script's fakeGitHub in its values.
type fakeGitHubKey struct{}

// startGitHub starts a fake GitHub for the script, at GITHUB_API_URL, and
// keeps it for the github command.
func startGitHub(env *testscript.Env) {
	api := testutil.NewFakeAPI(http.StatusCreated, "{}")
	server := httptest.NewServer(api)
	env.Defer(server.Close)
	env.Setenv("GITHUB_API_URL", server.URL)
	env.Values[fakeGitHubKey{}] = fakeGitHub{api: api, server: server}
}

// github controls the script's fake GitHub: github respond, github
// respond-once, github requests or github stop.
func github(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("github does not support !")
	}
	fake, ok := ts.Value(fakeGitHubKey{}).(fakeGitHub)
	if !ok {
		ts.Fatalf("the script has no fake GitHub")
	}
	switch {
	case len(args) == 3 && (args[0] == "respond" || args[0] == "respond-once"):
		status, err := strconv.Atoi(args[1])
		ts.Check(err)
		respond := fake.api.Respond
		if args[0] == "respond-once" {
			respond = fake.api.RespondOnce
		}
		respond(status, args[2])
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
		ts.Fatalf("usage: github respond|respond-once status body | " +
			"github requests | github stop")
	}
}
