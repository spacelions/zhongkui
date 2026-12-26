package store

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// serviceLock is the empty file beside the database that the service locks as
// long as it runs.
const serviceLock = "service.lock"

// LockService takes the lock that says that the service runs, and fails when
// another process holds it. Closing what it returns drops it, and so does the
// system however the process ends. A process opens it once: closing a second
// handle would drop the lock.
func LockService(home string) (io.Closer, error) {
	file, err := openLock(folder(home), serviceLock)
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

// ServiceHolder returns the ID of the process that holds the service's lock,
// or 0 when none does. It takes no lock. The process that holds the lock must
// not call it: closing the file would drop the lock.
func ServiceHolder(home string) (int, error) {
	file, err := openIn(folder(home), serviceLock, os.O_RDWR)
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

// LogFile returns the path of the service's log below home, where macOS keeps
// programs' logs.
func LogFile(home string) string {
	return filepath.Join(home, "Library", "Logs", "zk", "service.log")
}
