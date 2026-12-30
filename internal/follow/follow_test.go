package follow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

func mustRepo(t *testing.T, raw string) sharedkernel.Repository {
	t.Helper()
	repo, err := sharedkernel.ParseRepository(raw)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func mustEntry(t *testing.T, repository, project, name string) Entry {
	t.Helper()
	entry, err := NewEntry(repository, project, name)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

type fakeStore struct {
	records      []Record
	loadErr      error
	writeErr     error
	replaceCalls int
	deleteCalls  int
	lastRepo     sharedkernel.Repository
	lastProjects []Project
}

func (f *fakeStore) Load(context.Context) ([]Record, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return slices.Clone(f.records), nil
}

func (f *fakeStore) Replace(
	_ context.Context, repository sharedkernel.Repository, projects []Project,
) error {
	f.replaceCalls++
	f.lastRepo = repository
	f.lastProjects = slices.Clone(projects)
	return f.writeErr
}

func (f *fakeStore) Delete(
	_ context.Context, repository sharedkernel.Repository,
) error {
	f.deleteCalls++
	f.lastRepo = repository
	return f.writeErr
}

func TestParseRepositoryAndNewEntry(t *testing.T) {
	for _, valid := range []string{"o/r", "O/R", "a/b/c", ".config/repo"} {
		repo, err := parseRepository(valid)
		if err != nil || repo.String() != valid {
			t.Errorf("parseRepository(%q) = %q, %v", valid, repo, err)
		}
		entry, err := NewEntry(valid, "p1", "one")
		if err != nil || entry.Repository.String() != valid ||
			entry.Project != "p1" || entry.Name != "one" {
			t.Errorf("NewEntry(%q) = %+v, %v", valid, entry, err)
		}
	}

	for _, bad := range []string{
		"",
		"bad name",
		"./..",
		"o /r",
		"o/r\nforged\x1b[2J\x00",
	} {
		wantQuoted := fmt.Sprintf("%q", bad)
		repo, err := parseRepository(bad)
		if err == nil || repo.String() != "" ||
			!errors.Is(err, sharedkernel.ErrRepository) ||
			!strings.Contains(err.Error(), wantQuoted) {
			t.Errorf("parseRepository(%q) = %q, %v; want wrapped error naming %s",
				bad, repo, err, wantQuoted)
		}
		entry, err := NewEntry(bad, "p1", "one")
		if err == nil || entry != (Entry{}) ||
			!errors.Is(err, sharedkernel.ErrRepository) ||
			!strings.Contains(err.Error(), wantQuoted) {
			t.Errorf("NewEntry(%q) = %+v, %v; want wrapped error naming %s",
				bad, entry, err, wantQuoted)
		}
	}
}

func TestListMethods(t *testing.T) {
	var none List
	if len(none.Projects()) != 0 || none.Repositories() != nil ||
		none.Follows("o/r") {
		t.Errorf("empty list: projects=%v repos=%v",
			none.Projects(), none.Repositories())
	}

	list := List{
		mustEntry(t, "o/s", "q", "two"),
		mustEntry(t, "o/s", "p", "one"),
		mustEntry(t, "o/r", "p", "one"),
		mustEntry(t, "O/R", "q", "two"),
		mustEntry(t, "a/b", "p", "one"),
	}
	if got := list.Projects(); !slices.Equal(got, []string{"p", "q"}) {
		t.Errorf("Projects() = %v, want [p q]", got)
	}
	wantRepos := []sharedkernel.Repository{
		mustRepo(t, "a/b"),
		mustRepo(t, "O/R"),
		mustRepo(t, "o/s"),
	}
	if got := list.Repositories(); !slices.Equal(got, wantRepos) {
		t.Errorf("Repositories() = %v, want %v", got, wantRepos)
	}
	if !list.Follows("O/s") || !list.Follows("o/r") || list.Follows("o/t") {
		t.Error("Follows did not match expected case-insensitive membership")
	}
	for _, bad := range []string{"", "bad", "o/r\n"} {
		if list.Follows(bad) {
			t.Errorf("Follows(%q) = true, want false", bad)
		}
	}
}

func TestWatchlistNow(t *testing.T) {
	ctx := t.Context()
	if got, err := New(&fakeStore{}).Now(ctx); got != nil || err != nil {
		t.Errorf("empty store: got %v, %v", got, err)
	}

	records := []Record{
		{Repository: "a/b", Project: "p1", Name: "one"},
		{Repository: "o/r", Project: "p2", Name: "two"},
	}
	got, err := New(&fakeStore{records: records}).Now(ctx)
	want := List{
		mustEntry(t, "a/b", "p1", "one"),
		mustEntry(t, "o/r", "p2", "two"),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Now() = %v, %v; want %v", got, err, want)
	}

	loadErr := errors.New("load failed")
	if got, err := New(&fakeStore{loadErr: loadErr}).Now(ctx); got != nil ||
		!errors.Is(err, loadErr) {
		t.Errorf("Now() load error = %v, %v; want nil, %v", got, err, loadErr)
	}

	bad := "o/r\nforged\x1b[2J\x00"
	wantQuoted := fmt.Sprintf("%q", bad)
	badRecords := []Record{
		{Repository: "a/b", Project: "p1", Name: "ok"},
		{Repository: bad, Project: "p2", Name: "bad"},
	}
	got, err = New(&fakeStore{records: badRecords}).Now(ctx)
	if got != nil || err == nil ||
		!errors.Is(err, sharedkernel.ErrRepository) ||
		!strings.Contains(err.Error(), wantQuoted) {
		t.Errorf("Now() malformed = %v, %v; want nil and wrapped error naming %s",
			got, err, wantQuoted)
	}
}

func TestWatchlistFollowAndUnfollow(t *testing.T) {
	ctx := t.Context()
	st := &fakeStore{}
	wl := New(st)
	repo := mustRepo(t, "O/R")
	projects := []Project{{ID: "p1", Name: "one"}, {ID: "p2", Name: "two"}}

	var zero sharedkernel.Repository
	if err := wl.Follow(ctx, zero, projects); !errors.Is(
		err, sharedkernel.ErrRepository,
	) || !strings.Contains(err.Error(), `""`) || st.replaceCalls != 0 {
		t.Errorf("Follow(zero) = %v, replaceCalls = %d", err, st.replaceCalls)
	}
	if err := wl.Unfollow(ctx, zero); !errors.Is(
		err, sharedkernel.ErrRepository,
	) || !strings.Contains(err.Error(), `""`) || st.deleteCalls != 0 {
		t.Errorf("Unfollow(zero) = %v, deleteCalls = %d", err, st.deleteCalls)
	}

	if err := wl.Follow(ctx, repo, projects); err != nil {
		t.Fatal(err)
	}
	if st.replaceCalls != 1 || st.lastRepo != repo ||
		!slices.Equal(st.lastProjects, projects) {
		t.Errorf("Replace call = (%d, %v, %v)",
			st.replaceCalls, st.lastRepo, st.lastProjects)
	}

	if err := wl.Unfollow(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if st.deleteCalls != 1 || st.lastRepo != repo {
		t.Errorf("Delete call = (%d, %v)", st.deleteCalls, st.lastRepo)
	}

	writeErr := errors.New("write failed")
	st.writeErr = writeErr
	if err := wl.Follow(ctx, repo, projects); !errors.Is(err, writeErr) {
		t.Errorf("Follow write err = %v; want %v", err, writeErr)
	}
	if err := wl.Unfollow(ctx, repo); !errors.Is(err, writeErr) {
		t.Errorf("Unfollow write err = %v; want %v", err, writeErr)
	}
}
