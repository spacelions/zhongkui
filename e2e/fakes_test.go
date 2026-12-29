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
	ts.Check(testutil.WriteProgram(filepath.Join(bin, name), []byte(script), 0o755))
	first := bin + string(os.PathListSeparator)
	if path := ts.Getenv("PATH"); !strings.HasPrefix(path, first) {
		ts.Setenv("PATH", first+path)
	}
	return bin
}

// program makes each file a program: program bin/go writes what bin/go holds
// again, as a new file that can run. Scripts make their programs with it, not
// with chmod: testscript's cp and the archive write a file while other scripts
// start processes, which may hold it open for writing, and Linux will not run
// a file that is open for writing.
func program(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) == 0 {
		ts.Fatalf("usage: program file...")
	}
	for _, arg := range args {
		path := ts.MkAbs(arg)
		data, err := os.ReadFile(path)
		ts.Check(err)
		ts.Check(testutil.WriteProgram(path, data, 0o755))
	}
}
