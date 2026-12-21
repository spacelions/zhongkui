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
// declares a command puts a fake nix of its own first on PATH, and no
// script runs the real one. A script that declares lint also puts a fake
// golangci-lint first on PATH: inside the dev shell, where the tests run,
// the real one is on PATH too.
//
// No script reaches GitHub. Each gets a fake GitHub of its own, at
// GITHUB_API_URL, which records every request and answers each with 201
// Created until the github command says otherwise:
//
//	github respond 403 '{"message": "..."}'  answer so from now on
//	github respond 201 '{}' 422 '{}'  answer the next request with 201,
//	                 and every one after it with 422
//	github requests  print the requests received since the last time
//	github summaries print the check runs received since the last time
//	github stop      shut the fake down, so connecting to it fails
//
// github respond takes one or more answers, each a status and a body: one
// per request, in turn, and the last one for every request after them.
// github requests prints each request's method, path and Authorization
// header and its JSON body, indented with the keys sorted, for cmp to
// compare whole. github summaries is for check runs whose summaries are
// too long to compare whole: for each request, it prints a line with the
// check run's name, status, conclusion, commit and title and its summary's
// size in bytes, as GitHub counts it, then the summary itself, as GitHub
// would show it. testscript passes no outside variables to the scripts, so
// CI's own GITHUB_* variables never reach them.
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

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/spacelions/zhongkui/internal/testutil"
)

var (
	// binDir holds the zk binary that the scripts run.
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
			"github":   github,
		},
	})
}

// setup puts zk first on PATH, starts the script's fake GitHub and, when
// coverage is on, gives the script a coverage directory of its own.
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
// requests, github summaries or github stop.
func github(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("github does not support !")
	}
	fake, ok := ts.Value(fakeGitHubKey{}).(fakeGitHub)
	if !ok {
		ts.Fatalf("the script has no fake GitHub")
	}
	switch {
	case len(args) >= 3 && len(args)%2 == 1 && args[0] == "respond":
		var answers []testutil.Answer
		for i := 1; i < len(args); i += 2 {
			status, err := strconv.Atoi(args[i])
			ts.Check(err)
			answers = append(answers,
				testutil.Answer{Status: status, Body: args[i+1]})
		}
		fake.api.Respond(answers[0], answers[1:]...)
	case len(args) == 1 && args[0] == "requests":
		// Always set stdout, even to nothing.
		out := ts.Stdout()
		for _, r := range fake.api.Take() {
			_, err := io.WriteString(out, r.String())
			ts.Check(err)
		}
	case len(args) == 1 && args[0] == "summaries":
		out := ts.Stdout()
		for _, r := range fake.api.Take() {
			_, err := io.WriteString(out, summary(ts, r))
			ts.Check(err)
		}
	case len(args) == 1 && args[0] == "stop":
		fake.server.Close()
	default:
		ts.Fatalf("usage: github respond status body [status body]... | " +
			"github requests | github summaries | github stop")
	}
}

// summary returns the check run that r creates, for github summaries: a
// line with its name, status, conclusion, commit, title and the size of
// its summary, then the summary and a newline.
func summary(ts *testscript.TestScript, r testutil.Request) string {
	var run struct {
		Name       string `json:"name"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		Output     struct {
			Title   string `json:"title"`
			Summary string `json:"summary"`
		} `json:"output"`
	}
	if err := json.Unmarshal(r.Body, &run); err != nil {
		ts.Fatalf("%s %s: not a check run: %v", r.Method, r.URI, err)
	}
	return fmt.Sprintf("%s: %s %s on %s: %s: %d bytes\n%s\n",
		run.Name, run.Status, run.Conclusion, run.HeadSHA, run.Output.Title,
		len(run.Output.Summary), run.Output.Summary)
}
