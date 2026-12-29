// Per-file diff line statistics from git diff-tree: counts added and deleted
// lines since the merge-base with rename detection and the attributes of a
// commit the caller names, excluding repository-top glob pathspecs and parsing
// NUL-delimited numstat records strictly. Also finds the commit that a name
// given to count from stands for.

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

// BranchOrCommit returns the full SHA of the commit that name stands for, and
// whether there is one: the latest commit of the branch of that name, found as
// BaseBranch finds it, or else the commit that git takes name for. So a tag
// never takes a branch's place. An empty name stands for none, and git is not
// asked.
func (r Repo) BranchOrCommit(
	ctx context.Context, name string,
) (string, bool, error) {
	if name == "" {
		return "", false, nil
	}
	sha, found, err := r.branchCommit(ctx, name)
	if err != nil || found {
		return sha, found, err
	}
	return r.Commit(ctx, name)
}

// DiffStats returns per-file line counts for commits reachable from head since
// it forked from base. Renames are detected so moved files count only edited
// lines, and git attributes come from the commit attrs, which need not be
// base, so that neither head nor base can hide files as binary with
// .gitattributes unless attrs does. Each pattern in exclude is applied as a
// case-sensitive repository-top glob exclusion.
func (r Repo) DiffStats(
	ctx context.Context, attrs, base, head string, exclude []string,
) ([]FileDiffStat, error) {
	args := append([]string{
		"--attr-source=" + attrs + "^{commit}",
		"diff-tree", "-r", "-z", "--numstat", "-M",
		"--no-ext-diff", "--no-textconv", "--merge-base",
		"--end-of-options", base + "^{commit}", head + "^{commit}", "--",
	}, pathspecs(exclude)...)
	out, _, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	return parseNumstat(out)
}

// pathspecs returns the pathspecs for every file from the repository's top
// directory but those that a pattern in exclude covers, each pattern a
// case-sensitive repository-top glob.
func pathspecs(exclude []string) []string {
	specs := []string{":(top)"}
	for _, pat := range exclude {
		specs = append(specs, ":(top,exclude,glob)"+pat)
	}
	return specs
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
