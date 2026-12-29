// Package git reads a repository through the local git program: whether a
// commit exists and its full SHA, which branch the base branch is and its
// latest commit, what a file holds at a commit, which files one commit
// changed since it forked from another, where the repository's top directory
// is, and the address of its remote origin. It reads commits and settings,
// never the files in the working tree, and it only reports what git says; the
// flows decide what that means.
//
// Every call runs git in Repo.Dir, so the repository is the one that
// contains that directory, and paths start at the repository's top
// directory. When git fails, the error carries git's own message, in
// English like the rest of zk's output. BaseBranch and BaseFile, which both
// zk verify and zk verdict use, add errors of their own for people: that
// the base branch, or the file on it, is missing.
//
// The base branch is always a branch, never a tag. Given a short name such
// as origin/main, git itself looks for a tag of that name before a branch,
// so a tag could take the base branch's place. BaseBranch looks only for
// the local branch of that name, refs/heads/<name>, and then for the
// remote-tracking branch, refs/remotes/<name>. It asks show-ref --verify
// for each by its full name, which show-ref, unlike rev-parse, never takes
// for another ref. It gives the branch's latest commit by its full SHA,
// and BaseFile reads files at that commit, so a flow that works from that
// SHA reads one commit, however the branch moves during its run.
//
// Revisions and ref names come after --end-of-options, so one that starts
// with a dash is not taken for an option, and a command that could also
// take paths ends its revisions with --, so a revision is not taken for a
// file of the same name.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Repo is the git repository that contains Dir.
type Repo struct {
	// Dir is a directory inside the repository's working tree, or a bare copy
	// owned by zk when isolated is set.
	Dir      string
	isolated bool
}

// Commit returns the full SHA of the commit that rev names, and whether rev
// names a commit.
func (r Repo) Commit(ctx context.Context, rev string) (string, bool, error) {
	return r.resolve(ctx, rev+"^{commit}")
}

// fileAt returns the content of the file at path in the commit rev, and
// whether the commit has a file there.
func (r Repo) fileAt(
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

// Branch is a branch and its latest commit, as BaseBranch found them.
type Branch struct {
	// Name is the branch's name as given, such as origin/main.
	Name string
	// SHA is the full SHA of the branch's latest commit.
	SHA string
}

// BaseBranch returns the base branch that name names: the local branch
// refs/heads/<name> or, when there is none, the remote-tracking branch
// refs/remotes/<name>. A tag, a commit or any other ref never counts, even
// when git would take name for it. It fails when neither branch exists.
func (r Repo) BaseBranch(ctx context.Context, name string) (Branch, error) {
	sha, found, err := r.branchCommit(ctx, name)
	if err != nil {
		return Branch{}, err
	}
	if !found {
		return Branch{}, fmt.Errorf("base branch %s not found", name)
	}
	return Branch{Name: name, SHA: sha}, nil
}

// branchCommit returns the full SHA of the latest commit of the branch name,
// the local one or else the remote-tracking one, and whether there is one.
func (r Repo) branchCommit(
	ctx context.Context, name string,
) (string, bool, error) {
	for _, ref := range []string{"refs/heads/" + name, "refs/remotes/" + name} {
		sha, found, err := r.refCommit(ctx, ref)
		if err != nil || found {
			return sha, found, err
		}
	}
	return "", false, nil
}

// BaseFile returns the content of the file at path on base's latest
// commit, the one that BaseBranch found. Unlike fileAt, it fails when there
// is no such file, with an error that names the file and the branch.
func (r Repo) BaseFile(
	ctx context.Context, base Branch, path string,
) ([]byte, error) {
	data, found, err := r.fileAt(ctx, base.SHA, path)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no %s on %s", path, base.Name)
	}
	return data, nil
}

// BlobID returns the git blob object ID of path on base's commit, and whether
// path exists as a blob on that commit.
func (r Repo) BlobID(
	ctx context.Context, base Branch, path string,
) (string, bool, error) {
	oid, found, err := r.resolve(ctx, base.SHA+":"+path)
	if err != nil || !found {
		return "", false, err
	}
	kind, _, err := r.git(ctx, "cat-file", "-t", "--end-of-options", oid)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(string(kind)) != "blob" {
		return "", false, nil
	}
	return oid, true, nil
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

// Origin returns the address of the repository's remote origin, as git would
// use it. It can hold a password, so the caller does not repeat it.
func (r Repo) Origin(ctx context.Context) (string, error) {
	out, _, err := r.git(ctx, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// refCommit returns the full SHA of the commit that ref points to, and
// whether ref exists. ref is a full ref name, such as refs/heads/main, and
// only the ref of exactly that name counts.
func (r Repo) refCommit(
	ctx context.Context, ref string,
) (string, bool, error) {
	_, code, err := r.git(ctx,
		"show-ref", "--verify", "--quiet", "--end-of-options", ref)
	if code == 1 {
		// With --quiet, show-ref exits 1 when the ref does not exist.
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	// The ref exists, and rev-parse takes a name for the ref of exactly
	// that name before any other. Without --quiet, a ref that points to no
	// commit, such as a remote-tracking ref set to a tree, fails with git's
	// reason.
	out, _, err := r.git(ctx,
		"rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", false, err
	}
	return strings.TrimSuffix(string(out), "\n"), true, nil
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
	sub := args[0]
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			sub = a
			break
		}
	}
	if r.isolated {
		args = append(slices.Clone(isolatedConfig), args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = r.Dir
	if r.isolated {
		cmd.Env = isolatedEnv(r.Dir)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		cmd.WaitDelay = 5 * time.Second
	} else {
		cmd.Env = gitEnv()
	}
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
		return nil, code, fmt.Errorf("git %s: %w", sub, err)
	}
	return nil, code, fmt.Errorf("git %s: %s", sub, msg)
}

// gitEnv returns the process environment with LC_ALL=C and without Git
// pathspec or inline config override variables that could weaken checks.
func gitEnv() []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS",
			"GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS",
			"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT":
			return true
		}
		return strings.HasPrefix(key, "GIT_CONFIG_KEY_") ||
			strings.HasPrefix(key, "GIT_CONFIG_VALUE_")
	})
	return append(env, "LC_ALL=C")
}
