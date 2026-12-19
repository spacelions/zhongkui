// Package e2e_test runs the compiled zk against scripts in testdata. Each
// script names the acceptance criterion it proves.
package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
)

// binDir holds the zk binary that the scripts run.
var binDir string

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "zk-e2e-")
	if err != nil {
		report("creating the binary directory:", err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			report("removing the binary directory:", err)
		}
	}()
	if err := build(dir); err != nil {
		report("building zk:", err)
		return 1
	}
	binDir = dir
	return m.Run()
}

// report writes a setup failure to stderr; TestMain has no *testing.T.
func report(what string, err error) {
	_, _ = fmt.Fprintln(os.Stderr, what, err)
}

// build compiles zk into dir. When GOCOVERDIR is set, as in CI, the binary
// records coverage there so it can be merged with the unit tests'. Without
// it, a coverage build would warn on stderr, so it is left out.
func build(dir string) error {
	args := []string{"build", "-o", filepath.Join(dir, "zk")}
	if os.Getenv("GOCOVERDIR") != "" {
		args = append(args, "-cover",
			"-coverpkg=github.com/spacelions/zhongkui/...")
	}
	args = append(args, "github.com/spacelions/zhongkui/cmd/zk")
	cmd := exec.CommandContext(context.Background(), "go", args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "testdata",
		Setup: func(env *testscript.Env) error {
			path := binDir + string(os.PathListSeparator) + env.Getenv("PATH")
			env.Setenv("PATH", path)
			if dir := os.Getenv("GOCOVERDIR"); dir != "" {
				env.Setenv("GOCOVERDIR", dir)
			}
			return nil
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"exitcode": exitCode,
		},
	})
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
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			ts.Fatalf("running %s: %v", args[1], err)
		}
		got = exit.ExitCode()
	}
	if got != want {
		ts.Fatalf("%s exited with %d, want %d", args[1], got, want)
	}
}
