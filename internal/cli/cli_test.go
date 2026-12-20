package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

// run executes zk with args and returns what it wrote to stdout and stderr.
func run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = Execute(t.Context(), Options{
		Version: "1.2.3",
		Args:    args,
		Stdout:  &out,
		Stderr:  &errOut,
	})
	return out.String(), errOut.String(), err
}

// TestProcessArgsIgnored checks that Execute never falls back to the
// process's own arguments, which cobra reads when it is given none.
func TestProcessArgsIgnored(t *testing.T) {
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })
	os.Args = []string{"zk", "nosuch"}
	if _, _, err := run(t); err != nil {
		t.Fatalf("Execute with no arguments read os.Args: %v", err)
	}
}

func TestVersion(t *testing.T) {
	stdout, stderr, err := run(t, "--version")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if stdout != "zk version 1.2.3\n" {
		t.Errorf("stdout = %q, want the version line", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
}

func TestHelp(t *testing.T) {
	help, stderr, err := run(t, "--help")
	if err != nil {
		t.Fatalf("Execute --help: %v", err)
	}
	for _, want := range []string{"zk verifies code", "--verbose", "--version"} {
		if !strings.Contains(help, want) {
			t.Errorf("help does not mention %q:\n%s", want, help)
		}
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	bare, bareErr, err := run(t)
	if err != nil {
		t.Fatalf("Execute with no arguments: %v", err)
	}
	if bare != help {
		t.Errorf("zk with no arguments printed\n%s\nwant the help:\n%s", bare, help)
	}
	if bareErr != "" {
		t.Errorf("stderr with no arguments = %q, want nothing", bareErr)
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown command", []string{"nosuch"}, `unknown command "nosuch"`},
		{"unknown flag", []string{"--nope"}, "unknown flag: --nope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, err := run(t, tt.args...)
			if _, ok := errors.AsType[usageError](err); !ok {
				t.Fatalf("Execute(%q) = %v, want a usage error", tt.args, err)
			}
			if err.Error() != tt.want {
				t.Errorf("error = %q, want %q", err, tt.want)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
			// Only Execute's report: cobra must print nothing itself.
			report := "zk: " + tt.want + "\nRun 'zk --help' for usage.\n"
			if stderr != report {
				t.Errorf("stderr = %q, want %q", stderr, report)
			}
		})
	}
}

func TestVerbose(t *testing.T) {
	plain, quiet, err := run(t)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if quiet != "" {
		t.Errorf("stderr without --verbose = %q, want nothing", quiet)
	}
	stdout, stderr, err := run(t, "--verbose")
	if err != nil {
		t.Fatalf("Execute --verbose: %v", err)
	}
	if stdout != plain {
		t.Errorf("stdout with --verbose differs:\n%s\nwant:\n%s", stdout, plain)
	}
	want := `level=DEBUG msg="zk started" version=1.2.3 command=zk`
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr = %q, want a debug line containing %q", stderr, want)
	}
}

func TestReport(t *testing.T) {
	usage := usageError{err: io.EOF}
	hint := "Run 'zk --help' for usage.\n"
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"no error", nil, ""},
		{"checks failed", ErrChecksFailed, ""},
		{"wrapped checks failed", fmt.Errorf("verify: %w", ErrChecksFailed), ""},
		{"other error", io.EOF, "zk: EOF\n"},
		{"usage error", usage, "zk: EOF\n" + hint},
		{
			"wrapped usage error", fmt.Errorf("parsing: %w", usage),
			"zk: parsing: EOF\n" + hint,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var w bytes.Buffer
			report(&w, tt.err)
			if w.String() != tt.want {
				t.Errorf("report(%v) wrote %q, want %q", tt.err, w.String(), tt.want)
			}
		})
	}
	if !errors.Is(usage, io.EOF) {
		t.Error("a usage error does not unwrap to the error it marks")
	}
}
