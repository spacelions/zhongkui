package service

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// logLimit is the size past which the log is put aside.
const logLimit = 10 << 20

// readyLog makes the log at path, when there is one, readable by its owner
// only, since launchd makes it with mode 0644 before zk runs, and then does
// what putAside does.
func readyLog(stderr io.Writer, path string) (*os.File, error) {
	err := os.Chmod(path, 0o600)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return putAside(stderr, path)
}

// putAside renames the log at path, when stderr is that file and it has grown
// past the limit, and returns a new one to log to; otherwise it returns nil.
func putAside(stderr io.Writer, path string) (*os.File, error) {
	file, ok := stderr.(*os.File)
	if !ok {
		return nil, nil
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	fresh, err := renamed(root, filepath.Base(path), file)
	return fresh, errors.Join(err, root.Close())
}

// renamed is putAside inside root, the log's folder.
func renamed(root *os.Root, name string, stderr *os.File) (*os.File, error) {
	log, err := root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ours, err := stderr.Stat()
	if err != nil || !os.SameFile(log, ours) || log.Size() <= logLimit {
		return nil, err
	}
	if err := root.Rename(name, name+".1"); err != nil {
		return nil, err
	}
	return root.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}
