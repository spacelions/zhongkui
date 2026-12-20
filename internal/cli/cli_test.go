package cli

import (
	"bytes"
	"os"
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
