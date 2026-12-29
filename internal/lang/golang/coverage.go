// Go's coverage data, as go test -coverprofile and go tool covdata textfmt
// write it, and the module's name, which starts every file name in it.

package golang

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/spacelions/zhongkui/internal/report"
)

// ModFile is where the module's name lives, from the repository's top
// directory.
const ModFile = "go.mod"

// moduleLine matches the line of go.mod that names the module: the name,
// quoted or not, and maybe a comment. The groups are the opening quote, the
// name and the closing quote.
var moduleLine = regexp.MustCompile("(?m)^[ \t]*module[ \t]+" +
	"([\"`]?)([\\w.~+-]+(?:/[\\w.~+-]+)*)([\"`]?)[ \t\r]*(?://.*)?$")

// ModulePath returns the module's name in gomod, the content of ModFile. It
// refuses a file without exactly one line that names the module.
func ModulePath(gomod []byte) (string, error) {
	found := moduleLine.FindAllSubmatch(gomod, -1)
	if len(found) != 1 || string(found[0][1]) != string(found[0][3]) {
		return "", errors.New("cannot find the module's name")
	}
	return string(found[0][2]), nil
}

// CoverageFile is one file of coverage data.
type CoverageFile struct {
	// Name is what errors call the file.
	Name string
	Data []byte
}

// coverageLine matches a line of coverage data after the first: the file, the
// line and column where the block starts and those where it ends, its number
// of statements, and how often it ran.
var coverageLine = regexp.MustCompile(
	`^([^:]+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)$`,
)

// CoverageBlocks returns the blocks in files, coverage data of module, the
// module's name. Each block is there once, however many lines and files it is
// on, and is covered when any of those lines says that it ran.
//
// It refuses a file that is not coverage data or holds no block, a block
// outside the module, and one whose number of statements differs between
// lines. A pull request's tests write this data, so the error names the file
// and the line's number, and never repeats the line.
func CoverageBlocks(
	module string, files []CoverageFile,
) ([]report.CoverageBlock, error) {
	all := blockSet{at: map[report.CoveragePlace]int{}}
	for _, file := range files {
		lines := strings.Split(
			strings.TrimSuffix(string(file.Data), "\n"), "\n",
		)
		switch lines[0] {
		case "mode: set", "mode: count", "mode: atomic":
		default:
			return nil, fmt.Errorf("%s, line 1: Go's coverage data starts "+
				"with a line such as mode: set", file.Name)
		}
		if len(lines) == 1 {
			return nil, fmt.Errorf("%s holds no block", file.Name)
		}
		for i, line := range lines[1:] {
			block, err := readBlock(module, line)
			if err == nil {
				err = all.add(block)
			}
			if err != nil {
				return nil, fmt.Errorf("%s, line %d: %w", file.Name, i+2, err)
			}
		}
	}
	return all.blocks, nil
}

// readBlock returns the block on line, a line of coverage data of module.
func readBlock(module, line string) (report.CoverageBlock, error) {
	malformed := errors.New("malformed block")
	fields := coverageLine.FindStringSubmatch(line)
	if fields == nil {
		return report.CoverageBlock{}, malformed
	}
	file, ok := strings.CutPrefix(fields[1], module+"/")
	if !ok || !fs.ValidPath(file) || strings.ContainsFunc(file, unprintable) {
		return report.CoverageBlock{},
			fmt.Errorf("not a file in module %s", module)
	}
	var n [5]int
	for i := range n {
		// 32 bits, so that no sum of statements overflows.
		number, err := strconv.ParseInt(fields[i+2], 10, 32)
		if err != nil {
			return report.CoverageBlock{}, malformed
		}
		n[i] = int(number)
	}
	return report.CoverageBlock{
		File: file,
		Line: n[0], Column: n[1], EndLine: n[2], EndColumn: n[3],
		Statements: n[4],
		// How often it ran can be any number, and only 0 is not at all.
		Covered: strings.Trim(fields[7], "0") != "",
	}, nil
}

// unprintable reports whether r is a control or format character, which a
// terminal can act on.
func unprintable(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf)
}

// blockSet holds each block once, in the order they were first added.
type blockSet struct {
	blocks []report.CoverageBlock
	at     map[report.CoveragePlace]int // where blocks holds each
}

// add adds b, or merges it with the block already there.
func (s *blockSet) add(b report.CoverageBlock) error {
	i, found := s.at[b.CoveragePlace]
	if !found {
		s.at[b.CoveragePlace] = len(s.blocks)
		s.blocks = append(s.blocks, b)
		return nil
	}
	if s.blocks[i].Statements != b.Statements {
		return errors.New("another number of statements than before")
	}
	s.blocks[i].Covered = s.blocks[i].Covered || b.Covered
	return nil
}
