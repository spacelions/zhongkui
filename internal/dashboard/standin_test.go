package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// followedFile, in a home folder, holds the JSON []FollowedRow of the fake
// FollowingStore.
const followedFile = "followed.json"

// testVersion is the version of the service that the stand-in Daemon names.
const testVersion = "v1"

// standInDaemon stands in for the Daemon that cmd/zk hands the flow: it counts
// how often it is asked, and answers with version and err.
type standInDaemon struct {
	version          string
	err              error
	ensured, stopped int
}

// EnsureRunning returns version, or err.
func (d *standInDaemon) EnsureRunning(context.Context) (string, error) {
	d.ensured++
	if d.err != nil {
		return "", d.err
	}
	return d.version, nil
}

// Stop returns err.
func (d *standInDaemon) Stop(context.Context) error {
	d.stopped++
	return d.err
}

// fileFollowingStore is a FollowingStore backed by followed.json in home,
// without touching SQLite.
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
