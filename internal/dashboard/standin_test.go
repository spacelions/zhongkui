package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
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
// import. It takes the lock, says that it runs, and waits until it is told to
// stop.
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
	version := testVersion
	if text, err := os.ReadFile(filepath.Join(home, versionFile)); err == nil {
		version = string(text)
	}
	err = s.Started(ctx, store.Service{
		PID: os.Getpid(), Version: version, Started: time.Now().Round(0),
	})
	if err == nil {
		<-ctx.Done()
	}
	return errors.Join(err, lock.Close(), s.Close())
}
