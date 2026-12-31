// program.go defines the assignment, pre-run file, and program types for
// preparing one AI step, along with PATH and POSIX-quoting helpers.

package ai

import (
	"slices"
	"strings"
)

const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// Assignment describes one non-interactive AI step for an adapter to prepare.
type Assignment struct {
	Vendor        string
	Model         string
	Instructions  string
	RunDir        string
	WorkDir       string
	Home          string
	TmpDir        string
	ExtraPathDirs []string
	Gate          []string
	Form          []byte
}

// File is one private file that must be written inside RunDir before the AI
// program starts.
type File struct {
	Path       string
	Data       []byte
	Executable bool
}

// Program describes the executable, arguments, working directory, explicit
// environment, and pre-run files needed to start one AI step.
type Program struct {
	Path  string
	Args  []string
	Dir   string
	Env   []string
	Files []File
}

// QuotePOSIX wraps s in POSIX single quotes so shell metacharacters stay data.
func QuotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// BuildPath builds a deduplicated PATH starting with programDir, then extra,
// then standard system directories.
func BuildPath(programDir string, extra []string) string {
	dirs := slices.Concat(
		[]string{programDir}, extra, strings.Split(systemPath, ":"),
	)
	var parts []string
	for _, dir := range dirs {
		if dir != "" && !slices.Contains(parts, dir) {
			parts = append(parts, dir)
		}
	}
	return strings.Join(parts, ":")
}
