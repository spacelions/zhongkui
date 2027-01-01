package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
)

const (
	// testVersion is the version of the flows that these tests make.
	testVersion = "v1"
	// versionFile, in a home folder, holds the version that the stand-in
	// service says it is, in place of testVersion.
	versionFile = "version"
	// recordFile, in a home folder, is where the stand-in for daemon's
	// storage keeps the service's record.
	recordFile = "record.json"
)

// standInRecords stands in for daemon's storage, which only cmd/zk may use:
// it keeps the service's record as JSON in recordFile in home, which the
// stand-in service, a child process, shares with the test. Save returns
// refuse, when set.
type standInRecords struct {
	home   string
	refuse error
}

// keptRecord is the form in which standInRecords keeps a record.
type keptRecord struct {
	PID     int
	Version string
	Started time.Time
}

// Load returns the record in home, or the zero Record when there is none.
func (r standInRecords) Load(context.Context) (Record, error) {
	text, err := os.ReadFile(filepath.Join(r.home, recordFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, err
	}
	var kept keptRecord
	if err := json.Unmarshal(text, &kept); err != nil {
		return Record{}, fmt.Errorf("a stored JSON text: %w", err)
	}
	return NewRecord(kept.PID, kept.Version, kept.Started)
}

// Save writes record beside the file and renames it into place, so that
// EnsureRunning, which reads it meanwhile, never reads half of one.
func (r standInRecords) Save(_ context.Context, record Record) error {
	if r.refuse != nil {
		return r.refuse
	}
	text, err := json.Marshal(keptRecord{
		PID: record.PID(), Version: record.Version(), Started: record.Started(),
	})
	if err != nil {
		return err
	}
	part := filepath.Join(r.home, recordFile+".part")
	if err := os.WriteFile(part, text, 0o600); err != nil {
		return err
	}
	return os.Rename(part, filepath.Join(r.home, recordFile))
}

// started returns when the service that the record names started, as daemon's
// storage hands it to poll's status.
func (r standInRecords) started(ctx context.Context) (time.Time, error) {
	record, err := r.Load(ctx)
	return record.Started(), err
}

// breakRecord leaves a record in home that cannot be read.
func breakRecord(t *testing.T, home string) {
	t.Helper()
	err := os.WriteFile(filepath.Join(home, recordFile), []byte("not JSON"),
		0o600)
	if err != nil {
		t.Fatal(err)
	}
}

// standInSupervisor plays macOS's service manager for EnsureRunning and Stop,
// which may not use the launchd adapter in tests: it runs each program it is
// handed as a child process with that program's HOME, and ends it when it is
// told to stop. It notes each program it was handed and each home it was told
// to stop, and Start returns refuse, when set, after noting the program.
type standInSupervisor struct {
	mu       sync.Mutex
	refuse   error
	programs []Program
	stops    []string
	running  *exec.Cmd
	// ended is closed when running has ended.
	ended chan struct{}
}

// Start stops the program that runs, if one does, and starts program.
func (s *standInSupervisor) Start(ctx context.Context, program Program) error {
	if err := s.Stop(ctx, program.Home); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.programs = append(s.programs, program)
	if s.refuse != nil {
		return s.refuse
	}
	// The service outlives the call that started it.
	cmd := exec.CommandContext(context.WithoutCancel(ctx),
		program.Path, program.Args...)
	cmd.Env = append(os.Environ(), "HOME="+program.Home)
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	s.running, s.ended = cmd, ended
	return nil
}

// Stop ends the program that runs, if one does, and returns once it has
// ended.
func (s *standInSupervisor) Stop(ctx context.Context, home string) error {
	s.mu.Lock()
	s.stops = append(s.stops, home)
	cmd, ended := s.running, s.ended
	s.running, s.ended = nil, nil
	s.mu.Unlock()
	if cmd == nil {
		return nil
	}
	err := cmd.Process.Signal(syscall.SIGTERM)
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// handed returns the programs that Start was handed.
func (s *standInSupervisor) handed() []Program {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.programs)
}

// stopped returns the homes that Stop was told to stop.
func (s *standInSupervisor) stopped() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.stops)
}

// standIn is what this test binary does when the stand-in supervisor runs it
// as zk dashboard run: it stands in for the service. It takes the lock, saves
// the service's record with the version in versionFile, or testVersion,
// through standInRecords, and waits until it is told to stop.
func standIn() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	home := os.Getenv("HOME")
	s := store.New(home)
	err := s.Open(ctx)
	if err != nil {
		return err
	}
	lock, err := lockService(home)
	if err != nil {
		return errors.Join(err, s.Close())
	}
	version := testVersion
	if text, err := os.ReadFile(filepath.Join(home, versionFile)); err == nil {
		version = string(text)
	}
	record, err := NewRecord(os.Getpid(), version, time.Now().Round(0))
	if err == nil {
		err = standInRecords{home: home}.Save(ctx, record)
	}
	if err == nil {
		<-ctx.Done()
	}
	return errors.Join(err, lock.Close(), s.Close())
}

// standInProgress stands in for the poll progress that EnsureRunning reads.
type standInProgress struct {
	mu       sync.Mutex
	progress poll.Progress
	err      error
}

// Progress returns the progress it was given, or its error.
func (p *standInProgress) Progress(context.Context) (poll.Progress, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.progress, p.err
}

// fail has Progress return err from now on.
func (p *standInProgress) fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}
