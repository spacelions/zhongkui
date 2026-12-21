// Package git reads a repository through the local git program: whether a
// commit exists, what a file holds at a commit, which files the current
// commit changed since it forked from another, and where the repository's
// top directory is. It only reports what git says; the flows decide what
// that means.
//
// Every call runs git in Repo.Dir, so the repository is the one that
// contains that directory, and paths start at the repository's top
// directory. When git fails, the error carries git's own message, in
// English like the rest of zk's output.
//
// Revisions come after --end-of-options, so one that starts with a dash is
// not taken for an option, and a command that could also take paths ends
// its revisions with --, so a revision is not taken for a file of the same
// name.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Repo is the git repository that contains Dir.
type Repo struct {
	// Dir is a directory inside the repository's working tree.
	Dir string
}

// HasCommit reports whether rev names a commit.
func (r Repo) HasCommit(ctx context.Context, rev string) (bool, error) {
	return r.exists(ctx, rev+"^{commit}")
}

// FileAt returns the content of the file at path in the commit rev, and
// whether the commit has a file there.
func (r Repo) FileAt(
	ctx context.Context, rev, path string,
) ([]byte, bool, error) {
	object := rev + ":" + path
	found, err := r.exists(ctx, object)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	data, _, err := r.git(ctx, "cat-file", "--end-of-options", "blob", object)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// ChangedFiles returns the paths that the current commit changed since it
// forked from the commit rev: the files it added, changed, deleted or turned
// into another kind of file, such as a symbolic link. Renames are not looked
// for, so a rename gives both of its paths. What rev changed after the fork
// does not count, and neither does the working tree.
func (r Repo) ChangedFiles(ctx context.Context, rev string) ([]string, error) {
	// diff-tree, unlike git diff, ignores settings such as diff.relative
	// that would change what it lists. The final -- stops git from taking a
	// revision for a file of the same name.
	out, _, err := r.git(ctx, "diff-tree", "-r", "-z", "--name-only",
		"--no-renames", "--merge-base", "--end-of-options",
		rev+"^{commit}", "HEAD", "--")
	if err != nil {
		return nil, err
	}
	// -z ends every path with a NUL, so the last field is empty.
	paths := strings.Split(string(out), "\x00")
	return paths[:len(paths)-1], nil
}

// Root returns the absolute path of the repository's top directory, the
// root of its working tree.
func (r Repo) Root(ctx context.Context) (string, error) {
	out, _, err := r.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	// git ends the path with a newline.
	return strings.TrimSuffix(string(out), "\n"), nil
}

// exists reports whether git can resolve object.
func (r Repo) exists(ctx context.Context, object string) (bool, error) {
	_, code, err := r.git(ctx,
		"rev-parse", "--verify", "--quiet", "--end-of-options", object)
	if code == 1 {
		// With --quiet, rev-parse exits 1 when the object does not exist.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// git runs git with args and returns its standard output and exit code.
func (r Repo) git(ctx context.Context, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, 0, nil
	}
	code := -1
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	}
	msg := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "fatal: ")
	if msg == "" {
		// git did not run, or said nothing: keep the cause.
		return nil, code, fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil, code, fmt.Errorf("git %s: %s", args[0], msg)
}
