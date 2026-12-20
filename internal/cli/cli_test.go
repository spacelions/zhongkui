package cli

import (
	"bytes"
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

// TestOptions checks that Execute reports the version it is given and
// writes to the streams it is given. The end-to-end scripts cannot: their
// zk is a local build, version dev, writing to the process's own streams.
func TestOptions(t *testing.T) {
	stdout, stderr, err := run(t, "--version")
	if err != nil || stdout != "zk version 1.2.3\n" || stderr != "" {
		t.Errorf("zk --version = %q, %q, %v; want the version on stdout",
			stdout, stderr, err)
	}
	_, stderr, err = run(t, "--verbose")
	if err != nil || !strings.Contains(stderr, "version=1.2.3") {
		t.Errorf("zk --verbose: stderr %q, %v; want a log line with the version",
			stderr, err)
	}
}
