package verify

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/nix"
)

// The coverage part judges by the base branch's settings and go.mod, says what
// it found when it passes too, and starts nothing but git.
func TestRunCoverage(t *testing.T) {
	dir := initRepo(t, "[commands]\nbuild = \"echo never\"\n\n"+
		"[coverage]\nthreshold = 50\n")
	writeFile(t, dir, "go.mod", "module example.com/m\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "name the module")
	// With no nix, a build that starts would fail with another error.
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty")+
		string(os.PathListSeparator)+dirOfProgram(t, "git"))
	flow := New(git.Repo{Dir: dir}, nix.Shell{})

	// The working tree's own copies count for nothing.
	writeFile(t, dir, ".zhongkui/config.toml", "[coverage]\nthreshold = 0\n")
	writeFile(t, dir, "go.mod", "module example.com/other\n")
	data := t.TempDir()
	const start = "mode: set\nexample.com/m/a.go:1.2,3.4 1 1\n"
	writeFile(t, data, "half.out", start+"example.com/m/a.go:5.6,7.8 1 0\n")
	writeFile(t, data, "third.out", start+"example.com/m/a.go:5.6,7.8 2 0\n")
	writeFile(t, data, "bad.out", start+"nonsense\n")
	run := func(names ...string) (Result, error) {
		paths := make([]string, len(names))
		for i, name := range names {
			paths[i] = filepath.Join(data, name)
		}
		return flow.Run(t.Context(), Options{
			Base: "main", LinesBase: "main", Part: "coverage",
			CoverageData: paths,
		})
	}
	for name, want := range map[string]Result{
		"half.out": {Report: "coverage:\n" +
			"  default: 1 of 2 statements, 50.0% (threshold 50%)\n"},
		"third.out": {Failed: true, Report: "coverage too low:\n" +
			"  default: 1 of 3 statements, 33.3% (threshold 50%), too low\n" +
			"not covered in default:\n" +
			"  a.go:5.6,7.8\n"},
	} {
		if got, err := run(name); err != nil || got != want {
			t.Errorf("Run(%s) = %+v, %v; want %+v", name, got, err, want)
		}
	}

	wantError := func(want string, names ...string) {
		t.Helper()
		got, err := run(names...)
		if err == nil || err.Error() != want || got != (Result{}) {
			t.Errorf("Run(%q) = %+v, %v; want error %q", names, got, err, want)
		}
	}
	const cannot = "cannot read coverage data: "
	gone, bad := filepath.Join(data, "gone.out"), filepath.Join(data, "bad.out")
	wantError(cannot+"open "+gone+": no such file or directory",
		"half.out", "gone.out")
	wantError(cannot+bad+", line 3: malformed block", "half.out", "bad.out")
	wantError("the coverage data has no statement outside coverage.exclude")

	runGit(t, dir, "commit", "-q", "-am", "own settings")
	writeFile(t, dir, "go.mod", "go 1.27\n")
	runGit(t, dir, "commit", "-q", "-am", "no module")
	wantError("go.mod on main: cannot find the module's name", "half.out")
	runGit(t, dir, "rm", "-q", "go.mod")
	runGit(t, dir, "commit", "-q", "-m", "no go.mod")
	wantError("no go.mod on main", "half.out")
}
