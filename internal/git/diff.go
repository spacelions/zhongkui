// Per-file diff line statistics from git diff-tree: counts added and deleted
// lines since the merge-base with rename detection and base-commit attributes,
// excluding repository-top glob pathspecs and parsing NUL-delimited numstat
// records strictly.

package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
)

// FileDiffStat is one changed file's line counts from git diff-tree --numstat.
type FileDiffStat struct {
	// Path is the repository-relative path of the file, or the destination
	// path when the file was renamed.
	Path string
	// Added and Deleted are the added and deleted line counts. Both are 0
	// when Binary is true.
	Added   int
	Deleted int
	// Binary reports whether git treated the file as binary ("-\t-").
	Binary bool
}

// DiffStats returns per-file line counts for commits reachable from head since
// it forked from base. Renames are detected so moved files count only edited
// lines, and git attributes come from base so the current branch cannot hide
// files as binary with .gitattributes. Each pattern in exclude is applied as a
// case-sensitive repository-top glob exclusion.
func (r Repo) DiffStats(
	ctx context.Context, base, head string, exclude []string,
) ([]FileDiffStat, error) {
	args := make([]string, 0, 14+len(exclude))
	args = append(args,
		"--attr-source="+base+"^{commit}",
		"diff-tree", "-r", "-z", "--numstat", "-M",
		"--no-ext-diff", "--no-textconv", "--merge-base",
		"--end-of-options", base+"^{commit}", head+"^{commit}",
		"--", ":(top)",
	)
	for _, pat := range exclude {
		args = append(args, ":(top,exclude,glob)"+pat)
	}
	out, _, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	return parseNumstat(out)
}

// parseNumstat parses NUL-delimited git diff-tree --numstat -z -M output.
func parseNumstat(out []byte) ([]FileDiffStat, error) {
	if len(out) == 0 {
		return nil, nil
	}
	var stats []FileDiffStat
	rest := out
	for len(rest) > 0 {
		var rec []byte
		var ok bool
		rec, rest, ok = bytes.Cut(rest, []byte{0})
		if !ok {
			return nil, errors.New("malformed numstat: missing NUL terminator")
		}
		stat, isRename, err := parseNumstatRecord(rec)
		if err != nil {
			return nil, err
		}
		if isRename {
			oldPath, afterOld, hasOld := bytes.Cut(rest, []byte{0})
			newPath, afterNew, hasNew := bytes.Cut(afterOld, []byte{0})
			if !hasOld || !hasNew || len(oldPath) == 0 || len(newPath) == 0 {
				return nil, errors.New(
					"malformed numstat: truncated rename entry",
				)
			}
			stat.Path = string(newPath)
			rest = afterNew
		}
		stats = append(stats, stat)
	}
	return stats, nil
}

func parseNumstatRecord(rec []byte) (FileDiffStat, bool, error) {
	addedField, afterAdded, hasFirst := bytes.Cut(rec, []byte{'\t'})
	deletedField, pathField, hasSecond := bytes.Cut(afterAdded, []byte{'\t'})
	if !hasFirst || !hasSecond {
		return FileDiffStat{}, false, errors.New(
			"malformed numstat: missing tab separator",
		)
	}
	isRename := len(pathField) == 0
	stat := FileDiffStat{Path: string(pathField)}
	if string(addedField) == "-" && string(deletedField) == "-" {
		stat.Binary = true
		return stat, isRename, nil
	}
	added, err := parseCount(addedField)
	if err != nil {
		return FileDiffStat{}, false, err
	}
	deleted, err := parseCount(deletedField)
	if err != nil {
		return FileDiffStat{}, false, err
	}
	stat.Added = added
	stat.Deleted = deleted
	return stat, isRename, nil
}

func parseCount(field []byte) (int, error) {
	n, err := strconv.Atoi(string(field))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("malformed numstat count %q", field)
	}
	return n, nil
}
