package golang

import (
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestModulePath(t *testing.T) {
	for _, tt := range []struct{ gomod, want string }{
		{"module example.com/m\n\ngo 1.27\n", "example.com/m"},
		{"module m", "m"},
		{"\n// module old\n\n\tmodule  example.com/a-b_c.d~e/v2 \n", "example.com/a-b_c.d~e/v2"},
		{"module example.com/m // the module\n", "example.com/m"},
		{"module example.com/m//the module\n", "example.com/m"},
		{"module \"example.com/m\" // quoted\n", "example.com/m"},
		{"module `example.com/m`\n", "example.com/m"},
		{"module example.com/m\r\ngo 1.27\r\n", "example.com/m"},
		{"go 1.27\nmodule example.com/m\nrequire modules.example/x v1.0.0\n", "example.com/m"},
	} {
		got, err := ModulePath([]byte(tt.gomod))
		if err != nil || got != tt.want {
			t.Errorf("ModulePath(%q) = %q, %v; want %q",
				tt.gomod, got, err, tt.want)
		}
	}
	for _, gomod := range []string{
		"", "go 1.27\n", "module\n", "module \n", "module\nexample.com/m\n",
		"// module example.com/m\n", "module (\n\texample.com/m\n)\n",
		"module \"example.com/m\n", "module \"example.com/m`\n",
		"module example.com/m\"\n", "module \"\"\n",
		"module \"example.com/\\x6d\"\n", "module example.com/m other\n",
		"module /m\n", "module m/\n", "module example.com/m\x1b[2J\n",
		"modules example.com/m\n",
		"module example.com/m\nmodule example.com/n\n",
	} {
		got, err := ModulePath([]byte(gomod))
		if err == nil || got != "" ||
			err.Error() != "cannot find the module's name" {
			t.Errorf("ModulePath(%q) = %q, %v; want an error", gomod, got, err)
		}
	}
}

// block is a block that starts at line and column and ends at endLine and
// endColumn.
func block(
	file string, line, column, endLine, endColumn, statements int,
) report.CoverageBlock {
	return report.CoverageBlock{
		File: file,
		Line: line, Column: column, EndLine: endLine, EndColumn: endColumn,
		Statements: statements,
	}
}

// covered is b when it ran.
func covered(b report.CoverageBlock) report.CoverageBlock {
	b.Covered = true
	return b
}

// The files in testdata are what Go 1.27.5 wrote for the tests of a small
// module, example.com/m, and for one run of its program:
//
//	go test -race -coverpkg=./... -coverprofile=coverage-unit.txt ./part ./cmd/m
//	go build -cover -coverpkg=./... -o m ./cmd/m && GOCOVERDIR=d ./m &&
//	  go tool covdata textfmt -i=d -o=coverage-e2e.txt
//
// The first has the block in main.go twice, once for each package's tests.
// Both have the block of a function without a statement.
func TestCoverageBlocksOfRealData(t *testing.T) {
	unit := CoverageFile{"unit.out", fixture(t, "coverage-unit.txt")}
	e2e := CoverageFile{"e2e.out", fixture(t, "coverage-e2e.txt")}
	const mainFile, part = "cmd/m/main.go", "part/part.go"
	run := block(mainFile, 6, 2, 7, 1, 1)
	ifBig := covered(block(part, 5, 2, 5, 11, 1))
	big := block(part, 6, 3, 7, 1, 1)
	ifBelow := block(part, 8, 2, 8, 11, 1)
	below := block(part, 9, 3, 11, 1, 2)
	small := block(part, 12, 2, 12, 16, 1)
	nothing := block(part, 16, 17, 16, 17, 0)
	unused := block(part, 20, 2, 21, 1, 1)
	for _, tt := range []struct {
		name  string
		files []CoverageFile
		want  []report.CoverageBlock
	}{
		{"unit", []CoverageFile{unit}, []report.CoverageBlock{
			run, ifBig, big, covered(ifBelow), covered(below),
			covered(small), nothing, unused,
		}},
		{"end to end", []CoverageFile{e2e}, []report.CoverageBlock{
			covered(run), ifBig, covered(big), ifBelow, below, small,
			nothing, unused,
		}},
		{"both", []CoverageFile{unit, e2e}, []report.CoverageBlock{
			covered(run), ifBig, covered(big), covered(ifBelow),
			covered(below), covered(small), nothing, unused,
		}},
		{
			"both, the other way",
			[]CoverageFile{e2e, unit},
			[]report.CoverageBlock{
				covered(run), ifBig, covered(big), covered(ifBelow),
				covered(below), covered(small), nothing, unused,
			},
		},
		{"none", nil, nil},
	} {
		got, err := CoverageBlocks("example.com/m", tt.files)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s: CoverageBlocks = %+v, %v; want %+v",
				tt.name, got, err, tt.want)
		}
	}
}

func TestCoverageBlocksLines(t *testing.T) {
	for _, tt := range []struct {
		line string
		want report.CoverageBlock
	}{
		{"m/a.go:1.2,3.4 5 0", block("a.go", 1, 2, 3, 4, 5)},
		{"m/a.go:1.2,3.4 5 000", block("a.go", 1, 2, 3, 4, 5)},
		{"m/a.go:1.2,3.4 5 10", covered(block("a.go", 1, 2, 3, 4, 5))},
		{"m/a.go:1.2,3.4 0 1", covered(block("a.go", 1, 2, 3, 4, 0))},
		// How often a block ran can be more than any integer type holds.
		{
			"m/a.go:1.2,3.4 5 99999999999999999999",
			covered(block("a.go", 1, 2, 3, 4, 5)),
		},
		{"m/ä/b c,d.go:1.2,3.4 5 0", block("ä/b c,d.go", 1, 2, 3, 4, 5)},
	} {
		for _, end := range []string{"", "\n"} {
			got, err := CoverageBlocks("m", []CoverageFile{
				{"x.out", []byte("mode: count\n" + tt.line + end)},
			})
			if err != nil || !slices.Equal(got, []report.CoverageBlock{tt.want}) {
				t.Errorf("CoverageBlocks(%q) = %+v, %v; want %+v",
					tt.line+end, got, err, tt.want)
			}
		}
	}
}

// Every error names the file and the line, and none repeats the line, which a
// pull request's tests wrote.
func TestCoverageBlocksErrors(t *testing.T) {
	const (
		start = "x.out, line 1: Go's coverage data starts with a line such as " +
			"mode: set"
		malformed = "x.out, line 3: malformed block"
		outside   = "x.out, line 3: not a file in module example.com/m"
		differs   = "x.out, line 3: another number of statements than before"
	)
	for first, want := range map[string]string{
		"":                                 start,
		"\n":                               start,
		"\nmode: set\n":                    start,
		"mode: \n":                         start,
		"mode: evil\n":                     start,
		"mode:set\n":                       start,
		"mode: set\r\n":                    start,
		"mode: set":                        "x.out holds no block",
		"mode: set\n":                      "x.out holds no block",
		"mode: set\n\n":                    "x.out, line 2: malformed block",
		"mode: set\nmode: set\n":           "x.out, line 2: malformed block",
		"example.com/m/a.go:1.2,3.4 1 1\n": start,
	} {
		checkCoverageError(t, first, want)
	}
	for line, want := range map[string]string{
		"SECRET":                                  malformed,
		"":                                        malformed,
		"example.com/m/a.go:1.2,3.4 1 -1":         malformed,
		"example.com/m/a.go:1.2,3.4 -1 1":         malformed,
		"example.com/m/a.go:1.2,3.4 1 +1":         malformed,
		"example.com/m/a.go:1.2,3.4 1.5 1":        malformed,
		"example.com/m/a.go:1.2,3.4 1 1.5":        malformed,
		"example.com/m/a.go:1.2,3.4 1":            malformed,
		"example.com/m/a.go:1.2,3.4 1 1 1":        malformed,
		"example.com/m/a.go:1.2,3.4 1 1 ":         malformed,
		"example.com/m/a.go:1.2,3.4 1 1\r":        malformed,
		" example.com/m/a.go:1.2,3.4 1 1":         outside,
		"example.com/m/a.go:1.2 1 1":              malformed,
		"example.com/m/a.go:-1.2,3.4 1 1":         malformed,
		"example.com/m/a.go:1.2,3.4 2147483648 1": malformed,
		"example.com/m/a.go:2147483648.2,3.4 1 1": malformed,
		// Two lines that ran into each other.
		"example.com/m/a.go:1.2,3.4 1 0example.com/m/b.go:1.2,3.4 1 1": malformed,
		"example.com/mm/a.go:1.2,3.4 1 1":                              outside,
		"example.com/m:1.2,3.4 1 1":                                    outside,
		"example.com/m/:1.2,3.4 1 1":                                   outside,
		"example.org/m/a.go:1.2,3.4 1 1":                               outside,
		"SECRET.go:1.2,3.4 1 1":                                        outside,
		"example.com/m/../a.go:1.2,3.4 1 1":                            outside,
		"example.com/m/b/../../a.go:1.2,3.4 1 1":                       outside,
		"example.com/m//a.go:1.2,3.4 1 1":                              outside,
		"example.com/m/./a.go:1.2,3.4 1 1":                             outside,
		"example.com/m/\xff.go:1.2,3.4 1 1":                            outside,
		"example.com/m/\x1b[2Ja.go:1.2,3.4 1 1":                        outside,
		"example.com/m/a\t.go:1.2,3.4 1 1":                             outside,
		"example.com/m/a\u009b2J.go:1.2,3.4 1 1":                       outside,
		"example.com/m/a\u202eog.go:1.2,3.4 1 1":                       outside,
		// Line 2 gives this block one statement.
		"example.com/m/a.go:9.2,9.4 2 1": differs,
		"example.com/m/a.go:9.2,9.4 0 0": differs,
	} {
		checkCoverageError(t,
			"mode: set\nexample.com/m/a.go:9.2,9.4 1 1\n"+line+"\n", want)
	}
}

func checkCoverageError(t *testing.T, data, want string) {
	t.Helper()
	// A good file beside it changes nothing.
	good := CoverageFile{
		"good.out", []byte("mode: set\nexample.com/m/good.go:1.2,3.4 1 1\n"),
	}
	bad := CoverageFile{"x.out", []byte(data)}
	for _, files := range [][]CoverageFile{{bad}, {good, bad}, {bad, good}} {
		got, err := CoverageBlocks("example.com/m", files)
		if err == nil || err.Error() != want || got != nil ||
			strings.Contains(err.Error(), "SECRET") {
			t.Errorf("CoverageBlocks(%q) = %+v, %v; want error %q",
				data, got, err, want)
		}
	}
}

// Files must agree with each other too.
func TestCoverageBlocksFilesDiffer(t *testing.T) {
	_, err := CoverageBlocks("m", []CoverageFile{
		{"unit.out", []byte("mode: set\nm/a.go:1.2,3.4 1 1\n")},
		{"e2e.out", []byte("mode: set\nm/b.go:1.2,3.4 1 1\nm/a.go:1.2,3.4 2 1\n")},
	})
	want := "e2e.out, line 3: another number of statements than before"
	if err == nil || err.Error() != want {
		t.Errorf("CoverageBlocks = %v, want %q", err, want)
	}
}
