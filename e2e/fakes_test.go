package e2e_test

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// fakeNix installs a fake nix in $WORK/bin, first on PATH, in place of any
// earlier one: fakenix, fakenix fail [stderr-file], fakenix broken or
// fakenix breaking.
func fakeNix(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("fakenix does not support !")
	}
	switch {
	case len(args) == 0:
		install(ts, "nix", testutil.FakeNix)
	case len(args) <= 2 && args[0] == "fail":
		stderr := ""
		if len(args) == 2 {
			stderr = ts.ReadFile(args[1])
		}
		bin := install(ts, "nix", testutil.FailingNix)
		ts.Check(os.WriteFile(filepath.Join(bin, "nix.stderr"),
			[]byte(stderr), 0o600))
	case len(args) == 1 && args[0] == "broken":
		install(ts, "nix", testutil.BrokenNix)
	case len(args) == 1 && args[0] == "breaking":
		install(ts, "nix", testutil.BreakingNix)
	default:
		ts.Fatalf("usage: fakenix [fail [stderr-file] | broken | breaking]")
	}
}

// fakeAgy installs a custom fake agy script from file into $WORK/bin, first on
// PATH, so e2e lifecycle scripts can drive deterministic fake reviewer runs.
func fakeAgy(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: fakeagy script-file")
	}
	install(ts, "agy", ts.ReadFile(args[0]))
}

// fakeLint installs a fake golangci-lint in $WORK/bin, first on PATH.
func fakeLint(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 0 {
		ts.Fatalf("usage: fakelint")
	}
	install(ts, "golangci-lint", testutil.FakeGolangciLint)
}

// install writes the program into $WORK/bin, puts that directory first on
// PATH, unless it already is, and returns it.
func install(ts *testscript.TestScript, name, script string) string {
	bin := filepath.Join(ts.Getenv("WORK"), "bin")
	ts.Check(os.MkdirAll(bin, 0o755))
	ts.Check(os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755))
	first := bin + string(os.PathListSeparator)
	if path := ts.Getenv("PATH"); !strings.HasPrefix(path, first) {
		ts.Setenv("PATH", first+path)
	}
	return bin
}
