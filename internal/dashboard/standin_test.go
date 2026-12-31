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
	// followedFile holds JSON []FollowedRow shared with the child stand-in.
	followedFile = "followed.json"
)

// testVersion is the version of the flows that these tests make.
const testVersion = "v1"

// fileFollowingStore is a FollowingStore backed by followed.json in home so parent
// tests and the stand-in OS process share state without touching SQLite.
type fileFollowingStore struct{ home string }

func (w fileFollowingStore) Load(context.Context) (follow.List, error) {
	raw, err := os.ReadFile(filepath.Join(w.home, followedFile))
	if errors.Is(err, fs.ErrNotExist) {
		return follow.List{}, nil
	}
	if err != nil {
		return follow.List{}, err
	}
	var rows []FollowedRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return follow.List{}, err
	}
	return listFromFollowed(rows)
}

func listFromFollowed(rows []FollowedRow) (follow.List, error) {
	groups := map[sharedkernel.Repository][]follow.Project{}
	var order []sharedkernel.Repository
	for _, r := range rows {
		repo, err := follow.ParseRepository(r.Repository)
		if err != nil {
			return follow.List{}, err
		}
		project, err := follow.NewProject(r.Project, r.Name)
		if err != nil {
			return follow.List{}, err
		}
		if _, ok := groups[repo]; !ok {
			order = append(order, repo)
		}
		groups[repo] = append(groups[repo], project)
	}
	items := make([]follow.Followed, 0, len(order))
	for _, repo := range order {
		item, err := follow.NewFollowed(repo, groups[repo])
		if err != nil {
			return follow.List{}, err
		}
		items = append(items, item)
	}
	return follow.NewList(items)
}

func (w fileFollowingStore) Save(
	ctx context.Context, item follow.Followed,
) error {
	cur, err := w.Load(ctx)
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(cur.All(), func(f follow.Followed) bool {
		return f.Repository().Equal(item.Repository())
	})
	next = append(next, item)
	list, err := follow.NewList(next)
	if err != nil {
		return err
	}
	return writeFollowed(w.home, list)
}

func (w fileFollowingStore) Delete(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	cur, err := w.Load(ctx)
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(cur.All(), func(f follow.Followed) bool {
		return f.Repository().Equal(repository)
	})
	list, err := follow.NewList(next)
	if err != nil {
		return err
	}
	return writeFollowed(w.home, list)
}

func writeFollowed(home string, list follow.List) error {
	var rows []FollowedRow
	for _, item := range list.All() {
		repo := item.Repository().String()
		for _, p := range item.Projects() {
			rows = append(rows, FollowedRow{
				Repository: repo, Project: p.ID(), Name: p.Name(),
			})
		}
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

// failingFollowingStore returns err from every FollowingStore method.
type failingFollowingStore struct{ err error }

func (f failingFollowingStore) Load(context.Context) (follow.List, error) {
	return follow.List{}, f.err
}

func (f failingFollowingStore) Save(
	context.Context, follow.Followed,
) error {
	return f.err
}

func (f failingFollowingStore) Delete(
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
	followed := fileFollowingStore{home: home}
	for err == nil && ctx.Err() == nil {
		err = look(ctx, followed, strings.Fields(looks), started)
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
	ctx context.Context, following FollowingStore, names []string, started time.Time,
) error {
	followed, err := following.Load(ctx)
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
	for _, item := range followed.All() {
		repo := item.Repository().String()
		for _, p := range item.Projects() {
			all = append(all, recordFollowed{
				Repository: repo, Project: p.ID(), Name: p.Name(),
			})
		}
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
