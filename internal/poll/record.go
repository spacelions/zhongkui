// Package poll defines zk's storage-free domain model for polling outside
// services: when to poll again, how long to wait after a poll without a
// response, from when changes in each followed thing count, and how poll
// progress and standings are derived. It polls the tracker and the forge
// through narrow consumer-side interfaces and translates their failures into
// poll's own internal failure value.
//
// Persistence guarantees enforced by internal/poll/sqlite against the real
// database schema:
//
//   - zk keeps one poll record per outside service (tracker and forge),
//     replacing that service's record on each poll;
//   - historical following entries inside poll records stay plain strings
//     without failing closed on odd values, while live followed entries come
//     from internal/follow as validated values;
//   - records owned by other packages are left untouched and unknown records
//     are ignored;
//   - a missing record loads as a zero Record;
//   - saving a zero Record is refused with ErrRecord;
//   - an unreadable stored record fails closed, naming which service's record
//     failed.
//
// Callers declare their own narrow interfaces or single-operation function
// types for what they need, and cmd/zk/main.go wires internal/poll/sqlite
// directly into internal/poll.
package poll

import (
	"context"
	"errors"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// ErrRecord reports an invalid poll record.
var ErrRecord = errors.New("invalid poll record")

// FollowingStore loads what zk follows now.
type FollowingStore interface {
	Load(ctx context.Context) (follow.List, error)
}

// Tracker polls the tracker and keeps what it brought.
type Tracker interface {
	Run(ctx context.Context, p tracker.Poll) (*tracker.Failure, error)
}

// Forge polls the forge and keeps what it brought.
type Forge interface {
	Run(ctx context.Context, p forge.Poll) (*forge.Failure, error)
}

// History loads the background service's start time and the last poll record
// of each outside service.
type History interface {
	Load(ctx context.Context) (Records, error)
}

// Store loads poll history and persists each outside service's poll record.
type Store interface {
	History
	SaveTracker(ctx context.Context, r Record) error
	SaveForge(ctx context.Context, r Record) error
}

// Entry is a plain-string historical copy of one followed repository and
// tracker project stored inside a poll record for change detection.
type Entry struct {
	Repository string
	Project    string
	Name       string
}

// Record is the persisted record of the last poll of one outside service.
type Record struct {
	// Started is when the background service that polled started.
	Started time.Time
	// Following is the plain-string snapshot of what zk followed then.
	Following []Entry
	// Asked is when the poll began, or zero when one is due, and Responded
	// when the outside service last responded.
	Asked     time.Time
	Responded time.Time
	// Failure is why it gave no response, or "", and Redirected whether
	// that was a redirect, which zk does not follow.
	Failure    string
	Redirected bool
	// Until is when it may be asked again, when it said how long to wait.
	Until time.Time
	// FollowedSince is when zk began writing down the changes of each
	// followed thing, by its key.
	FollowedSince map[string]time.Time
}

// IsZero reports whether r has no fields set.
func (r Record) IsZero() bool {
	return r.Started.IsZero() &&
		len(r.Following) == 0 &&
		r.Asked.IsZero() &&
		r.Responded.IsZero() &&
		r.Failure == "" &&
		!r.Redirected &&
		r.Until.IsZero() &&
		len(r.FollowedSince) == 0
}

// Records holds the background service's last start time together with the
// stored poll record of each outside service.
type Records struct {
	// Started is when the background service that runs, or ran last,
	// started, or zero when none has.
	Started time.Time
	Tracker Record
	Forge   Record
}

// snapshot pairs what zk follows now with the stored poll Records.
type snapshot struct {
	following      []Entry
	projects       []string
	repositories   []string
	repositoryKeys []string
	started        time.Time
	tracker        Record
	forge          Record
}

// read loads what zk follows before loading poll history, so live followed
// entries are never newer than the poll records they are compared against.
func read(
	ctx context.Context, followed FollowingStore, history History,
) (snapshot, error) {
	now, err := followed.Load(ctx)
	if err != nil {
		return snapshot{}, err
	}
	records, err := history.Load(ctx)
	if err != nil {
		return snapshot{}, err
	}
	all := now.All()
	var entries []Entry
	var repoKeys []string
	for _, item := range all {
		repo := item.Repository().String()
		repoKeys = append(repoKeys, item.Repository().Key())
		for _, p := range item.Projects() {
			entries = append(entries, Entry{
				Repository: repo,
				Project:    p.ID(),
				Name:       p.Name(),
			})
		}
	}
	repos := now.Repositories()
	var repoNames []string
	if len(repos) > 0 {
		repoNames = make([]string, 0, len(repos))
		for _, repo := range repos {
			repoNames = append(repoNames, repo.String())
		}
	}
	return snapshot{
		following:      entries,
		projects:       now.ProjectIDs(),
		repositories:   repoNames,
		repositoryKeys: repoKeys,
		started:        records.Started,
		tracker:        records.Tracker,
		forge:          records.Forge,
	}, nil
}
