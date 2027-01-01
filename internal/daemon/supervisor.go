package daemon

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spacelions/zhongkui/internal/poll"
)

const (
	// firstPolls is how long EnsureRunning waits for the service's first
	// polls.
	firstPolls = 2 * time.Minute
	// readInterval is how often it reads the database meanwhile.
	readInterval = 50 * time.Millisecond
)

// Program is what a Supervisor keeps running: a plain value, safe as its zero
// value.
type Program struct {
	// Path is the program to run, and Args its arguments.
	Path string
	Args []string
	// Home is its HOME.
	Home string
	// Tools are the installed tools whose folders go on its PATH, when they
	// are found.
	Tools []string
	// Log is the file that its standard error goes to.
	Log string
}

// Supervisor keeps a program running as zk's background service, and stops
// it.
type Supervisor interface {
	// Start stops the program that runs, if one does, and starts program.
	Start(ctx context.Context, program Program) error
	// Stop stops zk's background service of the user that runs zk, and
	// returns once it has ended. home does not choose which service it
	// stops: it says only where the file is that would start the service
	// again, and Stop takes that file away. So a temporary HOME does not
	// keep the user's real service safe.
	Stop(ctx context.Context, home string) error
}

// ReadPollProgress reads how far the background service's polls have come.
type ReadPollProgress func(ctx context.Context) (poll.Progress, error)

// EnsureRunning sees that a service of this version of zk runs, and has the
// supervisor start one when none does, and returns that version. It returns
// once that service has polled both the tracker and the forge for all that zk
// follows now, whether they responded or not. It reads the service's record
// through Records, on the store that its caller opened.
func (f Flow) EnsureRunning(ctx context.Context) (version string, err error) {
	running, _, err := f.service(ctx)
	if err == nil && !running {
		err = f.start(ctx)
	}
	if err != nil {
		return "", err
	}
	deadline := time.Now().Add(firstPolls)
	for {
		running, polled, err := f.service(ctx)
		if err != nil {
			return "", err
		}
		if running && polled {
			return f.version, nil
		}
		if !time.Now().Before(deadline) {
			return "", fmt.Errorf("zk's background service gave no first "+
				"response within %v; see %s", firstPolls, logFile(f.home))
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(readInterval):
		}
	}
}

// Stop stops the service, so that it stays stopped.
func (f Flow) Stop(ctx context.Context) error {
	return f.supervisor.Stop(ctx, f.home)
}

// start has the supervisor run this zk as the service: zk dashboard run, with
// the folders of gh, agy, nix and git on its PATH, since the supervisor passes
// on nothing from the shell.
func (f Flow) start(ctx context.Context) error {
	if f.executable == "" {
		return errors.New("cannot start zk's background service: the path " +
			"of the zk to run is empty")
	}
	return f.supervisor.Start(ctx, Program{
		Path: f.executable, Args: []string{"dashboard", "run"}, Home: f.home,
		Tools: []string{"gh", "agy", "nix", "git"},
		Log:   logFile(f.home),
	})
}

// service reports whether a service of this version runs, and whether it has
// polled both outside services for all that zk follows. It reads the
// service's record and its lock before the polls, so a newer service is never
// paired with an older one's polls.
func (f Flow) service(ctx context.Context) (running, polled bool, err error) {
	record, recordErr := f.records.Load(ctx)
	holder, holderErr := serviceHolder(f.home)
	if recordErr != nil {
		return false, false, errors.Join(recordErr, holderErr)
	}
	running = holder != 0 && holder == record.PID() &&
		record.Version() == f.version
	progress, progressErr := f.progress(ctx)
	return running, progress.Polled,
		errors.Join(holderErr, progressErr)
}
