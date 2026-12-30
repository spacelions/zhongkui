// Detached worktrees for review runs: checks out one pinned pull request
// commit into an isolated owner-only folder without hooks, symlinks, or
// maintainer credentials, and cleans that worktree up again after the run.

package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// AddWorktree checks out headSHA into a new detached worktree at dir with
// hooks disabled, symlinks materialized safely as regular files and no
// maintainer remote credentials.
func (c Copy) AddWorktree(ctx context.Context, dir, headSHA string) error {
	if err := c.checkWorktreeArgs(dir, headSHA, true); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("worktree directory already exists: %q", dir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	resolved, found, err := c.repo.Commit(ctx, headSHA)
	if err != nil {
		return err
	}
	if !found || resolved != headSHA {
		return fmt.Errorf("head commit %s not found", headSHA)
	}
	_, _, err = c.repo.git(
		ctx, "worktree", "add", "--detach", "--", dir, headSHA,
	)
	if err != nil {
		return err
	}
	return chmodDir(dir)
}

func chmodDir(dir string) error {
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return err
	}
	return errors.Join(parent.Chmod(filepath.Base(dir), 0o700), parent.Close())
}

// RemoveWorktree removes the detached worktree at dir (never following
// symlinks) and prunes stale worktree administrative entries from the bare
// copy. It is idempotent when dir is already absent.
func (c Copy) RemoveWorktree(ctx context.Context, dir string) error {
	if err := c.checkWorktreeArgs(dir, "", false); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && !info.IsDir() {
		return fmt.Errorf("worktree path is not a real directory: %q", dir)
	}
	var rmErr error
	if err == nil {
		if _, _, wErr := c.repo.git(
			ctx, "worktree", "remove", "--force", "--force", "--", dir,
		); wErr != nil {
			rmErr = removeWorktreeDir(dir)
		}
	}
	_, _, pruneErr := c.repo.git(ctx, "worktree", "prune", "--expire=now")
	return errors.Join(rmErr, pruneErr)
}

func (c Copy) checkWorktreeArgs(dir, headSHA string, needSHA bool) error {
	if c.repo.Dir == "" || !c.repo.isolated || c.repository == "" {
		return errors.New("git copy was not opened with OpenCopy")
	}
	p, err := sharedkernel.ParseAbsPath(dir)
	if err != nil || !p.IsClean() {
		return fmt.Errorf("worktree path must be a clean absolute path: %q",
			dir)
	}
	if needSHA {
		if _, err := sharedkernel.ParseCommitSHA(headSHA); err != nil {
			return fmt.Errorf("head %q is not a full hex object ID", headSHA)
		}
	}
	return nil
}

// removeWorktreeDir removes a real directory at dir without following
// symlinks, restoring owner write permissions on nested real subdirectories
// so read-only files unlink cleanly.
func removeWorktreeDir(dir string) error {
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	name := filepath.Base(dir)
	err = unlockTree(parent, name)
	err = errors.Join(err, parent.RemoveAll(name), parent.Close())
	return err
}

func unlockTree(root *os.Root, name string) error {
	err := root.Chmod(name, 0o700)
	sub, openErr := root.OpenRoot(name)
	if openErr != nil {
		return errors.Join(err, openErr)
	}
	d, dirErr := sub.Open(".")
	var entries []fs.DirEntry
	if dirErr == nil {
		var rErr error
		entries, rErr = d.ReadDir(-1)
		dirErr = errors.Join(rErr, d.Close())
	}
	walkErr := errors.Join(err, dirErr)
	for _, e := range entries {
		if e.Type().IsDir() {
			walkErr = errors.Join(walkErr, unlockTree(sub, e.Name()))
		}
	}
	return errors.Join(walkErr, sub.Close())
}
