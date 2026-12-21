// Package git reads a repository through the local git program: whether a
// commit exists and its full SHA, what a file holds at a commit, which
// files one commit changed since it forked from another, and where the
// repository's top directory is. It reads commits, never the files in the
// working tree, and it only reports what git says; the flows decide what
// that means.
//
// Every call runs git in Repo.Dir, so the repository is the one that
// contains that directory, and paths start at the repository's top
// directory. When git fails, the error carries git's own message, in
// English like the rest of zk's output. BaseFile, which both zk verify and
// zk verdict use to read files on the base branch, adds errors of its own
// for people: that the base branch or the file on it is missing.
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
	_, found, err := r.Commit(ctx, rev)
	return found, err
}

// Commit returns the full SHA of the commit that rev names, and whether rev
// names a commit.
func (r Repo) Commit(ctx context.Context, rev string) (string, bool, error) {
	return r.resolve(ctx, rev+"^{commit}")
}

// FileAt returns the content of the file at path in the commit rev, and
// whether the commit has a file there.
func (r Repo) FileAt(
	ctx context.Context, rev, path string,
) ([]byte, bool, error) {
	object := rev + ":" + path
	_, found, err := r.resolve(ctx, object)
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

// BaseFile returns the content of the file at path on the base branch's
// latest commit, the one that base names. Unlike FileAt, it fails when
// there is no such commit or no such file, with an error that says which.
func (r Repo) BaseFile(ctx context.Context, base, path string) ([]byte, error) {
	ok, err := r.HasCommit(ctx, base)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("base branch %s not found", base)
	}
	data, found, err := r.FileAt(ctx, base, path)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no %s on %s", path, base)
	}
	return data, nil
}

// ChangedFiles returns the paths that the commit head changed since it
// forked from the commit base: the files it added, changed, deleted or
// turned into another kind of file, such as a symbolic link. Renames are not
// looked for, so a rename gives both of its paths. What base changed after
// the fork does not count, and neither does the working tree.
func (r Repo) ChangedFiles(
	ctx context.Context, base, head string,
) ([]string, error) {
	// diff-tree, unlike git diff, ignores settings such as diff.relative
	// that would change what it lists. The final -- stops git from taking a
	// revision for a file of the same name.
	out, _, err := r.git(ctx, "diff-tree", "-r", "-z", "--name-only",
		"--no-renames", "--merge-base", "--end-of-options",
		base+"^{commit}", head+"^{commit}", "--")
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

// resolve returns the full name of the object that git resolves object to,
// and whether git can resolve it.
func (r Repo) resolve(
	ctx context.Context, object string,
) (string, bool, error) {
	out, code, err := r.git(ctx,
		"rev-parse", "--verify", "--quiet", "--end-of-options", object)
	if code == 1 {
		// With --quiet, rev-parse exits 1 when the object does not exist.
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSuffix(string(out), "\n"), true, nil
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
