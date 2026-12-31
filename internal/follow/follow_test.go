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
	repo, err := ParseRepository(raw)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func mustProject(t *testing.T, id, name string) Project {
	t.Helper()
	p, err := NewProject(id, name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustSub(
	t *testing.T, raw string, projects ...Project,
) Subscription {
	t.Helper()
	sub, err := NewSubscription(mustRepo(t, raw), projects)
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

type fakeStore struct {
	list        List
	loadErr     error
	writeErr    error
	saveCalls   int
	deleteCalls int
	lastSub     Subscription
	lastRepo    sharedkernel.Repository
}

func (f *fakeStore) Load(context.Context) (List, error) {
	if f.loadErr != nil {
		return List{}, f.loadErr
	}
	return f.list, nil
}

func (f *fakeStore) Save(_ context.Context, sub Subscription) error {
	f.saveCalls++
	f.lastSub = sub
	return f.writeErr
}

func (f *fakeStore) Delete(
	_ context.Context, repository sharedkernel.Repository,
) error {
	f.deleteCalls++
	f.lastRepo = repository
	return f.writeErr
}

func TestParseRepository(t *testing.T) {
	for _, valid := range []string{"o/r", "O/R", "a/b/c", ".config/repo"} {
		repo, err := ParseRepository(valid)
		if err != nil || repo.String() != valid {
			t.Errorf("ParseRepository(%q) = %q, %v", valid, repo, err)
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
		repo, err := ParseRepository(bad)
		if err == nil || repo.String() != "" ||
			!errors.Is(err, sharedkernel.ErrRepository) ||
			!strings.Contains(err.Error(), wantQuoted) {
			t.Errorf("ParseRepository(%q) = %q, %v; want wrapped error naming %s",
				bad, repo, err, wantQuoted)
		}
	}
}

func TestProjectValidationAndOrdering(t *testing.T) {
	var zero Project
	if !zero.IsZero() {
		t.Error("zero Project.IsZero() = false")
	}
	for _, bad := range [][2]string{
		{"", "one"},
		{"   \t", "one"},
		{"p1", ""},
		{"p1", " \n "},
	} {
		got, err := NewProject(bad[0], bad[1])
		if err == nil || !errors.Is(err, ErrProject) || !got.IsZero() {
			t.Errorf("NewProject(%q, %q) = %+v, %v; want ErrProject",
				bad[0], bad[1], got, err)
		}
	}

	a := mustProject(t, "p2", "alpha")
	aCopy := mustProject(t, "p2", "alpha")
	b := mustProject(t, "p1", "alpha")
	c := mustProject(t, "p0", "beta")
	if a.ID() != "p2" || a.Name() != "alpha" || a.IsZero() {
		t.Errorf("unexpected project fields: %+v", a)
	}
	if b.Compare(a) >= 0 || a.Compare(c) >= 0 || a.Compare(aCopy) != 0 {
		t.Errorf("unexpected Compare order for %+v, %+v, %+v", a, b, c)
	}
}

func TestSubscriptionValidationAndImmutability(t *testing.T) {
	var zeroRepo sharedkernel.Repository
	var zeroSub Subscription
	if !zeroSub.IsZero() {
		t.Error("zero Subscription.IsZero() = false")
	}
	p1 := mustProject(t, "p1", "beta")
	p2 := mustProject(t, "p2", "alpha")
	p3 := mustProject(t, "p3", "alpha")

	if _, err := NewSubscription(zeroRepo, []Project{p1}); !errors.Is(
		err, sharedkernel.ErrRepository,
	) {
		t.Errorf("zero repo err = %v; want ErrRepository", err)
	}
	if _, err := NewSubscription(mustRepo(t, "o/r"), nil); !errors.Is(
		err, ErrSubscription,
	) {
		t.Errorf("empty projects err = %v; want ErrSubscription", err)
	}
	if _, err := NewSubscription(
		mustRepo(t, "o/r"), []Project{{}},
	); !errors.Is(err, ErrProject) {
		t.Errorf("zero project err = %v; want ErrProject", err)
	}
	dup := mustProject(t, "p1", "other")
	if _, err := NewSubscription(
		mustRepo(t, "o/r"), []Project{p1, dup},
	); !errors.Is(err, ErrSubscription) {
		t.Errorf("duplicate project err = %v; want ErrSubscription", err)
	}

	input := []Project{p1, p3, p2}
	sub := mustSub(t, "O/R", input...)
	input[0] = mustProject(t, "x", "mutated")
	got := sub.Projects()
	want := []Project{p2, p3, p1}
	if !slices.Equal(got, want) || sub.Repository().String() != "O/R" ||
		sub.IsZero() {
		t.Errorf("sub = (%v, %v); want (O/R, %v)", sub.Repository(), got, want)
	}
	got[0] = mustProject(t, "y", "mutated")
	if !slices.Equal(sub.Projects(), want) {
		t.Error("mutating Projects() return affected Subscription")
	}
}

func TestListValidationAndMethods(t *testing.T) {
	var empty List
	if !empty.Empty() || empty.Subscriptions() != nil ||
		empty.Projects() != nil || empty.Repositories() != nil ||
		empty.Follows("o/r") {
		t.Errorf("empty list methods returned unexpected non-empty values")
	}
	gotEmpty, err := NewList(nil)
	if err != nil || !gotEmpty.Empty() {
		t.Errorf("NewList(nil) = %+v, %v", gotEmpty, err)
	}

	p1 := mustProject(t, "p", "one")
	p2 := mustProject(t, "q", "two")
	s1 := mustSub(t, "o/s", p2, p1)
	s2 := mustSub(t, "O/R", p1, p2)
	s3 := mustSub(t, "a/b", p1)

	if _, err := NewList([]Subscription{{}}); !errors.Is(err, ErrSubscription) {
		t.Errorf("zero sub err = %v; want ErrSubscription", err)
	}
	if _, err := NewList([]Subscription{
		mustSub(t, "o/r", p1),
		mustSub(t, "O/R", p2),
	}); !errors.Is(err, ErrSubscription) {
		t.Errorf("duplicate repo err = %v; want ErrSubscription", err)
	}

	input := []Subscription{s1, s2, s3}
	list, err := NewList(input)
	if err != nil {
		t.Fatal(err)
	}
	input[0] = s3
	if list.Empty() {
		t.Fatal("list unexpectedly empty")
	}
	wantRepos := []sharedkernel.Repository{
		mustRepo(t, "a/b"),
		mustRepo(t, "O/R"),
		mustRepo(t, "o/s"),
	}
	if got := list.Repositories(); !slices.Equal(got, wantRepos) {
		t.Errorf("Repositories() = %v; want %v", got, wantRepos)
	}
	if got := list.Projects(); !slices.Equal(got, []string{"p", "q"}) {
		t.Errorf("Projects() = %v; want [p q]", got)
	}
	subs := list.Subscriptions()
	if len(subs) != 3 || subs[0].Repository().String() != "a/b" ||
		subs[1].Repository().String() != "O/R" ||
		subs[2].Repository().String() != "o/s" {
		t.Errorf("Subscriptions() order = %+v", subs)
	}
	subs[0] = s1
	if list.Subscriptions()[0].Repository().String() != "a/b" {
		t.Error("mutating Subscriptions() return affected List")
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

func TestWatchlist(t *testing.T) {
	ctx := t.Context()
	sub := mustSub(t, "O/R", mustProject(t, "p1", "one"))
	repo := mustRepo(t, "O/R")

	var unconfigured Watchlist
	if got, err := unconfigured.Now(ctx); !got.Empty() ||
		!errors.Is(err, ErrUnconfigured) {
		t.Errorf("zero Now = %+v, %v; want ErrUnconfigured", got, err)
	}
	if err := unconfigured.Follow(ctx, sub); !errors.Is(err, ErrUnconfigured) {
		t.Errorf("zero Follow = %v; want ErrUnconfigured", err)
	}
	if err := unconfigured.Unfollow(ctx, repo); !errors.Is(err, ErrUnconfigured) {
		t.Errorf("zero Unfollow = %v; want ErrUnconfigured", err)
	}

	st := &fakeStore{}
	wl := New(st)
	if got, err := wl.Now(ctx); !got.Empty() || err != nil {
		t.Errorf("empty Now = %+v, %v", got, err)
	}
	list, err := NewList([]Subscription{sub})
	if err != nil {
		t.Fatal(err)
	}
	st.list = list
	if got, err := wl.Now(ctx); err != nil || len(got.Subscriptions()) != 1 {
		t.Errorf("Now() = %+v, %v", got, err)
	}
	loadErr := errors.New("load failed")
	st.loadErr = loadErr
	if got, err := wl.Now(ctx); !got.Empty() || !errors.Is(err, loadErr) {
		t.Errorf("Now() err = %+v, %v; want %v", got, err, loadErr)
	}

	var zeroSub Subscription
	if err := wl.Follow(ctx, zeroSub); !errors.Is(err, ErrSubscription) ||
		st.saveCalls != 0 {
		t.Errorf("Follow(zero) = %v, saveCalls = %d", err, st.saveCalls)
	}
	var zeroRepo sharedkernel.Repository
	if err := wl.Unfollow(ctx, zeroRepo); !errors.Is(
		err, sharedkernel.ErrRepository,
	) || st.deleteCalls != 0 {
		t.Errorf("Unfollow(zero) = %v, deleteCalls = %d", err, st.deleteCalls)
	}
	if err := wl.Follow(ctx, sub); err != nil || st.saveCalls != 1 ||
		st.lastSub.Repository() != repo {
		t.Errorf("Follow() = %v, calls = %d", err, st.saveCalls)
	}
	if err := wl.Unfollow(ctx, repo); err != nil || st.deleteCalls != 1 ||
		st.lastRepo != repo {
		t.Errorf("Unfollow() = %v, calls = %d", err, st.deleteCalls)
	}
	writeErr := errors.New("write failed")
	st.writeErr = writeErr
	if err := wl.Follow(ctx, sub); !errors.Is(err, writeErr) {
		t.Errorf("Follow write err = %v; want %v", err, writeErr)
	}
	if err := wl.Unfollow(ctx, repo); !errors.Is(err, writeErr) {
		t.Errorf("Unfollow write err = %v; want %v", err, writeErr)
	}
}
