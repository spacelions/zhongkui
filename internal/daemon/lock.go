package daemon

import (
	"errors"
	"io"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"

	"github.com/spacelions/zhongkui/internal/store"
)

// serviceLock is the empty file in zk's folder, beside the database, that the
// service locks as long as it runs.
const serviceLock = "service.lock"

// lockService takes the lock that says that the service runs, and fails when
// another process holds it. Closing what it returns drops it, and so does the
// system however the process ends. A process opens it once: closing a second
// handle would drop the lock.
func lockService(home string) (io.Closer, error) {
	file, err := openLock(store.Folder(home), serviceLock)
	if err != nil {
		return nil, err
	}
	err = unix.FcntlFlock(file.Fd(), unix.F_SETLK,
		&unix.Flock_t{Type: unix.F_WRLCK})
	if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
		err = errors.New("zk's background service runs already")
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// serviceHolder returns the ID of the process that holds the service's lock,
// or 0 when none does. It takes no lock. The process that holds the lock must
// not call it: closing the file would drop the lock.
func serviceHolder(home string) (int, error) {
	file, err := openIn(store.Folder(home), serviceLock, os.O_RDWR)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	lock := unix.Flock_t{Type: unix.F_WRLCK}
	err = unix.FcntlFlock(file.Fd(), unix.F_GETLK, &lock)
	holder := 0
	if err == nil && lock.Type != unix.F_UNLCK {
		holder = int(lock.Pid)
	}
	return holder, errors.Join(err, file.Close())
}

// openLock opens the lock file name in dir, and makes it when it is missing.
// It makes it with O_EXCL: without that, macOS can answer that there is no such
// file when several zk make it at once.
func openLock(dir, name string) (*os.File, error) {
	file, err := openIn(dir, name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
	if errors.Is(err, fs.ErrExist) {
		file, err = openIn(dir, name, os.O_RDWR)
	}
	return file, err
}

// openIn opens the file name in the folder dir, and nothing outside of it. A
// file that it makes is for the user alone.
func openIn(dir, name string, flag int) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	file, err := root.OpenFile(name, flag, 0o600)
	return file, errors.Join(err, root.Close())
}
