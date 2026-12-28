// zk keeps its own bare copy of each followed repository so it never touches
// the maintainer's working tree or git settings. This file opens that copy,
// fetches main and a pull request's commit over public HTTPS in a clean
// environment, checks main against the pinned commit, and reads the changed
// paths and added lines from a plain text diff for the review rules.

package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// FetchTimeout is the time limit of one fetch into zk's bare copy.
const FetchTimeout = 2 * time.Minute

// ErrPinMismatch means origin/main in zk's copy does not match the pinned SHA.
var ErrPinMismatch = errors.New("origin/main does not match the pinned commit")

var (
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	oidPattern   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// Copy is zk's isolated bare copy of one GitHub repository.
type Copy struct {
	repo       Repo
	repository string
}

// Comparison holds the pinned base branch, merge base, changed file paths and
// added lines between a pull request head and its merge base with main.
type Comparison struct {
	Main         Branch
	MergeBase    string
	ChangedFiles []string
	AddedLines   []string
}

// OpenCopy opens or initializes zk's isolated bare copy of repository
// (owner/name) under root, an absolute directory owned by zk.
func OpenCopy(ctx context.Context, root, repository string) (Copy, error) {
	if !filepath.IsAbs(root) {
		return Copy{}, errors.New("git copy root must be an absolute path")
	}
	owner, name, err := parseRepository(repository)
	if err != nil {
		return Copy{}, err
	}
	dir := filepath.Join(
		root, strings.ToLower(owner), strings.ToLower(name)+".git",
	)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Copy{}, err
	}
	repo := Repo{Dir: dir, isolated: true}
	_, err = os.Stat(filepath.Join(dir, "HEAD"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if _, _, err := repo.git(ctx, "init", "--bare", "-q"); err != nil {
			return Copy{}, err
		}
	case err != nil:
		return Copy{}, err
	}
	return Copy{repo: repo, repository: owner + "/" + name}, nil
}

// Repo returns the isolated Repo of this bare copy.
func (c Copy) Repo() Repo {
	return c.repo
}

// Fetch fetches main and headSHA from the repository's public HTTPS address
// without credentials, prompts, hooks, filters or submodules, and verifies
// that origin/main matches mainPin and that headSHA resolves to a commit.
func (c Copy) Fetch(
	ctx context.Context, mainPin, headSHA string,
) (Branch, error) {
	if err := c.checkInputs(mainPin, headSHA); err != nil {
		return Branch{}, err
	}
	fetchCtx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	address := "https://github.com/" + c.repository + ".git"
	_, _, err := c.repo.git(fetchCtx, "fetch", "--no-tags",
		"--no-recurse-submodules", "--end-of-options", address,
		"+refs/heads/main:refs/remotes/origin/main",
		"+"+headSHA+":refs/zk/heads/"+headSHA)
	if err != nil {
		return Branch{}, err
	}
	branch, err := c.pinnedMain(ctx, mainPin)
	if err != nil {
		return Branch{}, err
	}
	resolved, found, err := c.repo.Commit(ctx, headSHA)
	if err != nil {
		return Branch{}, err
	}
	if !found || resolved != headSHA {
		return Branch{}, fmt.Errorf("head commit %s not found", headSHA)
	}
	return branch, nil
}

// Compare compares origin/main with mainPin and returns the merge base,
// changed files and added lines from a forced text diff without external
// drivers or text conversions.
func (c Copy) Compare(
	ctx context.Context, mainPin, headSHA string,
) (Comparison, error) {
	if err := c.checkInputs(mainPin, headSHA); err != nil {
		return Comparison{}, err
	}
	branch, err := c.pinnedMain(ctx, mainPin)
	if err != nil {
		return Comparison{}, err
	}
	mergeBase, err := c.mergeBase(ctx, branch.SHA, headSHA)
	if err != nil {
		return Comparison{}, err
	}
	changed, err := c.repo.ChangedFiles(ctx, branch.SHA, headSHA)
	if err != nil {
		return Comparison{}, err
	}
	added, err := c.addedLines(ctx, mergeBase, headSHA)
	if err != nil {
		return Comparison{}, err
	}
	return Comparison{
		Main:         branch,
		MergeBase:    mergeBase,
		ChangedFiles: changed,
		AddedLines:   added,
	}, nil
}

// DiffPatch returns the full forced-text unified diff between the merge base
// of mainPin and headSHA without external diff drivers, text conversions or
// rename detection.
func (c Copy) DiffPatch(
	ctx context.Context, mainPin, headSHA string,
) ([]byte, error) {
	if err := c.checkInputs(mainPin, headSHA); err != nil {
		return nil, err
	}
	branch, err := c.pinnedMain(ctx, mainPin)
	if err != nil {
		return nil, err
	}
	mergeBase, err := c.mergeBase(ctx, branch.SHA, headSHA)
	if err != nil {
		return nil, err
	}
	out, _, err := c.repo.git(ctx, "diff-tree", "-r", "-p", "--text",
		"--no-ext-diff", "--no-textconv", "--no-renames", "--no-color",
		"--end-of-options", mergeBase+"^{commit}", headSHA+"^{commit}", "--")
	return out, err
}

// checkInputs validates that c was opened with OpenCopy and both SHAs are full
// lowercase hex object IDs.
func (c Copy) checkInputs(mainPin, headSHA string) error {
	if c.repo.Dir == "" || !c.repo.isolated || c.repository == "" {
		return errors.New("git copy was not opened with OpenCopy")
	}
	if !oidPattern.MatchString(mainPin) {
		return fmt.Errorf("main pin %q is not a full hex object ID", mainPin)
	}
	if !oidPattern.MatchString(headSHA) {
		return fmt.Errorf("head %q is not a full hex object ID", headSHA)
	}
	return nil
}

// pinnedMain resolves origin/main through Repo.BaseBranch and verifies it
// matches mainPin.
func (c Copy) pinnedMain(ctx context.Context, mainPin string) (Branch, error) {
	branch, err := c.repo.BaseBranch(ctx, "origin/main")
	if err != nil {
		return Branch{}, err
	}
	if branch.SHA != mainPin {
		return Branch{}, fmt.Errorf(
			"%w: got %s, want %s", ErrPinMismatch, branch.SHA, mainPin,
		)
	}
	return branch, nil
}

// mergeBase returns the merge base commit SHA of base and head.
func (c Copy) mergeBase(
	ctx context.Context, base, head string,
) (string, error) {
	out, _, err := c.repo.git(ctx, "merge-base", "--end-of-options",
		base+"^{commit}", head+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// addedLines collects every line added between mergeBase and head via a forced
// text diff without external drivers, text conversions or rename detection.
func (c Copy) addedLines(
	ctx context.Context, mergeBase, head string,
) ([]string, error) {
	out, _, err := c.repo.git(ctx, "diff-tree", "-r", "-p", "--text",
		"--no-ext-diff", "--no-textconv", "--no-renames", "--unified=0",
		"--no-color", "--end-of-options",
		mergeBase+"^{commit}", head+"^{commit}", "--")
	if err != nil {
		return nil, err
	}
	return parseAddedLines(out), nil
}

// parseAddedLines extracts added lines from a unified diff output.
func parseAddedLines(diff []byte) []string {
	var added []string
	inHunk := false
	for raw := range bytes.SplitSeq(diff, []byte{'\n'}) {
		line := string(raw)
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
		case inHunk && strings.HasPrefix(line, "+"):
			added = append(added, line[1:])
		}
	}
	return added
}

// parseRepository validates owner/name before using it in a path or HTTPS URL.
func parseRepository(repository string) (owner, name string, err error) {
	owner, name, ok := strings.Cut(repository, "/")
	if !ok || strings.Contains(name, "/") ||
		!ownerPattern.MatchString(owner) ||
		!repoPattern.MatchString(name) ||
		name == "." || name == ".." || strings.HasPrefix(name, "-") {
		return "", "", fmt.Errorf(
			"repository %q is not a valid owner/name", repository,
		)
	}
	return owner, name, nil
}
