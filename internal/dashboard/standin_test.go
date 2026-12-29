package dashboard

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
)

// The files in a home folder that steer the stand-in service.
const (
	// versionFile holds the version it says it is, in place of testVersion.
	versionFile = "version"
	// looksFile names the outside services that it writes a look for, in place
	// of both.
	looksFile = "looks"
)

// testVersion is the version of the flows that these tests make.
const testVersion = "v1"

// standIn is what the test binary does when the fake launchctl runs it as
// zk dashboard run: it stands in for the service, which this package may not
// import. It takes the lock, says that it runs, and keeps writing that it has
// looked at what zk follows, until it is told to stop.
func standIn() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	home := os.Getenv("HOME")
	s := store.New(home)
	err := s.Open(ctx)
	if err != nil {
		return err
	}
	lock, err := store.LockService(home)
	if err != nil {
		return errors.Join(err, s.Close())
	}
	version, looks := testVersion, store.Linear+" "+store.GitHub
	if text, err := os.ReadFile(filepath.Join(home, versionFile)); err == nil {
		version = string(text)
	}
	if text, err := os.ReadFile(filepath.Join(home, looksFile)); err == nil {
		looks = string(text)
	}
	started := time.Now().Round(0)
	err = s.Started(ctx, store.Service{
		PID: os.Getpid(), Version: version, Started: started,
	})
	for err == nil && ctx.Err() == nil {
		err = look(ctx, s, strings.Fields(looks), started)
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	return errors.Join(err, lock.Close(), s.Close())
}

// look writes a look at each of the outside services that names has.
func look(
	ctx context.Context, s store.Store, names []string, started time.Time,
) error {
	state, err := store.ReadState(ctx, s)
	for _, name := range names {
		if err == nil {
			err = s.KeepPoll(ctx, name, store.Poll{
				Service: started, Following: state.Following,
				Asked: started, Answered: started,
			})
		}
	}
	return err
}
