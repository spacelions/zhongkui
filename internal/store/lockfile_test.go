package store

import (
	"sync"
	"testing"
)

// TestOpenLockAtOnce checks that callers that no mutex keeps apart, as several
// zk are, can all open the lock file of a new folder at once.
func TestOpenLockAtOnce(t *testing.T) {
	for range 50 {
		dir := t.TempDir()
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				file, err := openLock(dir, lockFile)
				if err == nil {
					err = file.Close()
				}
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if t.Failed() {
			return
		}
	}
}
