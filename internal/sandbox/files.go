package sandbox

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// prepareScratch creates the owner-only subdirectories inside scratchDir
// through an os.Root handle so symlinks cannot escape scratchDir.
func prepareScratch(scratchDir string) error {
	root, err := os.OpenRoot(scratchDir)
	if err != nil {
		return err
	}
	for _, name := range scratchDirs {
		if err = ensurePrivateDir(root, name); err != nil {
			break
		}
	}
	return errors.Join(err, root.Close())
}

// ensurePrivateDir makes sure name inside root is a real directory (never a
// symlink or file) with mode 0700.
func ensurePrivateDir(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		if err := root.Mkdir(name, 0o700); err != nil {
			return err
		}
		return root.Chmod(name, 0o700)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a real directory", name)
	}
	return root.Chmod(name, 0o700)
}

// writeRunnerFiles renders try.sb and try.sh and writes them inside runDir
// through an os.Root handle without following symlinks.
func writeRunnerFiles(runDir string, data templateData) error {
	var profile, script bytes.Buffer
	err := tryProfile.Execute(&profile, data)
	if err == nil {
		err = tryScript.Execute(&script, data)
	}
	root, openErr := os.OpenRoot(runDir)
	if openErr != nil {
		return errors.Join(err, openErr)
	}
	if err == nil {
		err = writePrivateFile(root, profileName, profile.Bytes(), 0o600)
	}
	if err == nil {
		err = writePrivateFile(root, scriptName, script.Bytes(), 0o700)
	}
	return errors.Join(err, root.Close())
}

// writePrivateFile writes data to name inside root with exact mode perm,
// refusing symlinks and non-regular files.
func writePrivateFile(
	root *os.Root, name string, data []byte, perm fs.FileMode,
) error {
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC | syscall.O_NOFOLLOW
	file, err := root.OpenFile(name, flags, perm)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	chmodErr := file.Chmod(perm)
	closeErr := file.Close()
	return errors.Join(writeErr, chmodErr, closeErr)
}

// RemoveScratch removes scratchDir and all of its contents without following
// symlinks. It restores owner permissions on read-only subdirectories (such as
// Go's 0555 module cache) before removal, and returns nil when scratchDir is
// already absent.
func RemoveScratch(scratchDir string) error {
	if err := validatePath("scratch directory", scratchDir); err != nil {
		return err
	}
	parent, err := os.OpenRoot(filepath.Dir(scratchDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening scratch parent: %w", err)
	}
	err = removeScratchIn(parent, filepath.Base(scratchDir))
	return errors.Join(err, parent.Close())
}

// removeScratchIn removes the real directory name inside parent after making
// nested real subdirectories writable so read-only caches unlink cleanly.
func removeScratchIn(parent *os.Root, name string) error {
	info, err := parent.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() {
		return fmt.Errorf("scratch directory must be a real directory: %q", name)
	}
	return errors.Join(unlockDir(parent, name), parent.RemoveAll(name))
}

// unlockDir restores mode 0700 on the real directory name inside root and
// recursively on every real subdirectory inside it without following symlinks.
func unlockDir(root *os.Root, name string) error {
	err := root.Chmod(name, 0o700)
	sub, openErr := root.OpenRoot(name)
	if openErr != nil {
		return errors.Join(err, openErr)
	}
	dir, dirErr := sub.Open(".")
	var entries []fs.DirEntry
	if dirErr == nil {
		var readErr error
		entries, readErr = dir.ReadDir(-1)
		dirErr = errors.Join(readErr, dir.Close())
	}
	walkErr := errors.Join(err, dirErr)
	for _, entry := range entries {
		if entry.Type().IsDir() {
			walkErr = errors.Join(walkErr, unlockDir(sub, entry.Name()))
		}
	}
	return errors.Join(walkErr, sub.Close())
}
