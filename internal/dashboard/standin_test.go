package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
)

// The files in a home folder that steer the stand-in service and share
// fake followed entries between parent tests and the child stand-in process.
const (
	// versionFile holds the version it says it is, in place of testVersion.
	versionFile = "version"
	// looksFile names the outside services that it writes a look for, in place
	// of both.
	looksFile = "looks"
	// followedFile holds JSON []Followed shared with the child stand-in.
	followedFile = "followed.json"
)

// testVersion is the version of the flows that these tests make.
const testVersion = "v1"

// fileWatchlist is a Watchlist backed by followed.json in home so parent
// tests and the stand-in OS process share state without touching SQLite.
type fileWatchlist struct{ home string }

func (w fileWatchlist) Now(context.Context) (follow.List, error) {
	raw, err := os.ReadFile(filepath.Join(w.home, followedFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []Followed
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	var list follow.List
	for _, r := range rows {
		entry, err := follow.NewEntry(r.Repository, r.Project, r.Name)
		if err != nil {
			return nil, err
		}
		list = append(list, entry)
	}
	return list, nil
}

func (w fileWatchlist) Follow(
	ctx context.Context, repository sharedkernel.Repository,
	projects []follow.Project,
) error {
	if repository.String() == "" {
		_, err := follow.ParseRepository("")
		return err
	}
	cur, err := w.Now(ctx)
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(cur, func(e follow.Entry) bool {
		return e.Repository.Equal(repository)
	})
	for _, p := range projects {
		next = append(next, follow.Entry{
			Repository: repository, Project: p.ID, Name: p.Name,
		})
	}
	return writeFollowed(w.home, next)
}

func (w fileWatchlist) Unfollow(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	if repository.String() == "" {
		_, err := follow.ParseRepository("")
		return err
	}
	cur, err := w.Now(ctx)
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(cur, func(e follow.Entry) bool {
		return e.Repository.Equal(repository)
	})
	return writeFollowed(w.home, next)
}

func writeFollowed(home string, list follow.List) error {
	var rows []Followed
	for _, e := range list {
		rows = append(rows, Followed{
			Repository: e.Repository.String(),
			Project:    e.Project,
			Name:       e.Name,
		})
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(home, "followed-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close(), os.Remove(tmpName))
	}
	if err := tmp.Close(); err != nil {
		return errors.Join(err, os.Remove(tmpName))
	}
	return os.Rename(tmpName, filepath.Join(home, followedFile))
}

// failingWatchlist returns err from every Watchlist method.
type failingWatchlist struct{ err error }

func (f failingWatchlist) Now(context.Context) (follow.List, error) {
	return nil, f.err
}

func (f failingWatchlist) Follow(
	context.Context, sharedkernel.Repository, []follow.Project,
) error {
	return f.err
}

func (f failingWatchlist) Unfollow(
	context.Context, sharedkernel.Repository,
) error {
	return f.err
}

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
	version, looks := testVersion, "linear github"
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
	wl := fileWatchlist{home: home}
	for err == nil && ctx.Err() == nil {
		err = look(ctx, wl, strings.Fields(looks), started)
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	return errors.Join(err, lock.Close(), s.Close())
}

// look writes a poll of each of the outside services that names has, as
// polling keeps it.
func look(
	ctx context.Context, wl Watchlist, names []string, started time.Time,
) error {
	followed, err := wl.Now(ctx)
	for _, name := range names {
		if err == nil {
			err = keepRecord(ctx, os.Getenv("HOME"), name, record{
				Service: started, Following: recorded(followed),
				Asked: started, Responded: started,
			})
		}
	}
	return err
}

// record is the record of a poll, as polling keeps it in the table state.
type record struct {
	Service   time.Time        `json:"service"`
	Following []recordFollowed `json:"following"`
	Asked     time.Time        `json:"asked"`
	Responded time.Time        `json:"answered"`
}

// recordFollowed is what a record keeps of each repository and project that
// zk follows, as polling keeps it.
type recordFollowed struct {
	Repository string `json:"repository"`
	Project    string `json:"project"`
	Name       string `json:"name"`
}

// recorded is all of followed, as a record keeps it.
func recorded(followed follow.List) []recordFollowed {
	var all []recordFollowed
	for _, f := range followed {
		all = append(all, recordFollowed{
			Repository: f.Repository.String(),
			Project:    f.Project,
			Name:       f.Name,
		})
	}
	return all
}

// keepRecord keeps r as the record in the row name of the database in home,
// past the store, as polling does.
func keepRecord(ctx context.Context, home, name string, r record) error {
	text, err := json.Marshal(r)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`insert or replace into state values (?, ?)`, name, string(text))
	return errors.Join(err, db.Close())
}
