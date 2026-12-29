// The files that one commit holds, listed by git diff-tree against the tree
// of nothing, with the same exclusion pathspecs as the diff line statistics.

package git

import (
	"context"
	"os"
	"strings"
)

// Files returns the paths of the files in the commit rev, from the
// repository's top directory, but those that a pattern in exclude covers, as
// DiffStats reads the patterns. It reads that commit alone, so it works in a
// shallow clone, and never the working tree.
func (r Repo) Files(
	ctx context.Context, rev string, exclude []string,
) ([]string, error) {
	// The ID of the tree of nothing depends on the repository's hash, so
	// ask git for it. Compared with that tree, every file of rev is added.
	empty, _, err := r.git(ctx, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return nil, err
	}
	args := append([]string{
		"diff-tree", "-r", "-z", "--name-only", "--end-of-options",
		strings.TrimSuffix(string(empty), "\n"), rev + "^{commit}", "--",
	}, pathspecs(exclude)...)
	out, _, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	return nulPaths(out), nil
}

// nulPaths returns the paths in what git wrote with -z and --name-only.
func nulPaths(out []byte) []string {
	// -z ends every path with a NUL, so the last field is empty.
	paths := strings.Split(string(out), "\x00")
	return paths[:len(paths)-1]
}
