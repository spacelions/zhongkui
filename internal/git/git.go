// Package git reads a repository through the local git program: whether a
// commit exists, and what a file holds at a commit. It only reports what git
// says; the flows decide what that means.
//
// Every call runs git in Repo.Dir, so the repository is the one that
// contains that directory, and paths start at the repository's top
// directory. When git fails, the error carries git's own message, in
// English like the rest of zk's output.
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
	if !found {
		return nil, false, err
	}
	data, _, err := r.git(ctx, "cat-file", "--end-of-options", "blob", object)
	return data, true, err
}

// exists reports whether git can resolve object.
func (r Repo) exists(ctx context.Context, object string) (bool, error) {
	_, code, err := r.git(ctx,
		"rev-parse", "--verify", "--quiet", "--end-of-options", object)
	if code == 1 {
		// With --quiet, rev-parse exits 1 when the object does not exist.
		return false, nil
	}
	return err == nil, err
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
