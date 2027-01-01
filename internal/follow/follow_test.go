package follow

import (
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

func mustFollowed(
	t *testing.T, raw string, projects ...Project,
) Followed {
	t.Helper()
	item, err := NewFollowed(mustRepo(t, raw), projects)
	if err != nil {
		t.Fatal(err)
	}
	return item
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
	if !zero.isZero() {
		t.Error("zero Project.isZero() = false")
	}
	for _, bad := range [][2]string{
		{"", "one"},
		{"   \t", "one"},
		{"p1", ""},
		{"p1", " \n "},
	} {
		got, err := NewProject(bad[0], bad[1])
		if err == nil || !errors.Is(err, ErrProject) || !got.isZero() {
			t.Errorf("NewProject(%q, %q) = %+v, %v; want ErrProject",
				bad[0], bad[1], got, err)
		}
	}

	a := mustProject(t, "p2", "alpha")
	aCopy := mustProject(t, "p2", "alpha")
	b := mustProject(t, "p1", "alpha")
	c := mustProject(t, "p0", "beta")
	if a.ID() != "p2" || a.Name() != "alpha" || a.isZero() {
		t.Errorf("unexpected project fields: %+v", a)
	}
	if b.compare(a) >= 0 || a.compare(c) >= 0 || a.compare(aCopy) != 0 {
		t.Errorf("unexpected compare order for %+v, %+v, %+v", a, b, c)
	}
}

func TestFollowedValidationAndImmutability(t *testing.T) {
	var zeroRepo sharedkernel.Repository
	var zeroItem Followed
	if !zeroItem.IsZero() {
		t.Error("zero Followed.IsZero() = false")
	}
	p1 := mustProject(t, "p1", "beta")
	p2 := mustProject(t, "p2", "alpha")
	p3 := mustProject(t, "p3", "alpha")
	noRepository := Followed{projects: []Project{p1}}
	noProjects := Followed{repository: mustRepo(t, "o/r")}
	if !noRepository.IsZero() || !noProjects.IsZero() {
		t.Error("Followed missing its repository or projects is not zero")
	}

	if _, err := NewFollowed(zeroRepo, []Project{p1}); !errors.Is(
		err, ErrNoRepository,
	) || !errors.Is(err, sharedkernel.ErrRepository) {
		t.Errorf("zero repo err = %v; want ErrNoRepository, ErrRepository", err)
	}
	if _, err := NewFollowed(mustRepo(t, "o/r"), nil); !errors.Is(
		err, ErrFollowed,
	) {
		t.Errorf("empty projects err = %v; want ErrFollowed", err)
	}
	if _, err := NewFollowed(
		mustRepo(t, "o/r"), []Project{{}},
	); !errors.Is(err, ErrProject) {
		t.Errorf("zero project err = %v; want ErrProject", err)
	}
	dup := mustProject(t, "p1", "other")
	if _, err := NewFollowed(
		mustRepo(t, "o/r"), []Project{p1, dup},
	); !errors.Is(err, ErrFollowed) {
		t.Errorf("duplicate project err = %v; want ErrFollowed", err)
	}

	input := []Project{p1, p3, p2}
	item := mustFollowed(t, "O/R", input...)
	input[0] = mustProject(t, "x", "mutated")
	got := item.Projects()
	want := []Project{p2, p3, p1}
	if !slices.Equal(got, want) || item.Repository().String() != "O/R" ||
		item.IsZero() {
		t.Errorf("item = (%v, %v); want (O/R, %v)", item.Repository(), got, want)
	}
	got[0] = mustProject(t, "y", "mutated")
	if !slices.Equal(item.Projects(), want) {
		t.Error("mutating Projects() return affected Followed")
	}
}

// TestProjectIDsKeepTheirCase checks that projects whose IDs differ only in
// letter case are two projects of one repository.
func TestProjectIDsKeepTheirCase(t *testing.T) {
	lower := mustProject(t, "p1", "one")
	upper := mustProject(t, "P1", "two")
	item, err := NewFollowed(mustRepo(t, "o/r"), []Project{lower, upper})
	if err != nil || !slices.Equal(item.Projects(), []Project{lower, upper}) {
		t.Fatalf("NewFollowed(p1, P1) = %v, %v; want both", item.Projects(), err)
	}
	list, err := NewList([]Followed{item})
	if got := list.ProjectIDs(); err != nil ||
		!slices.Equal(got, []string{"P1", "p1"}) {
		t.Errorf("ProjectIDs() = %v, %v; want [P1 p1]", got, err)
	}
}

func TestListValidationAndMethods(t *testing.T) {
	var empty List
	if !empty.Empty() || empty.All() != nil ||
		empty.ProjectIDs() != nil || empty.Repositories() != nil ||
		empty.Follows("o/r") {
		t.Errorf("empty list methods returned unexpected non-empty values")
	}
	gotEmpty, err := NewList(nil)
	if err != nil || !gotEmpty.Empty() {
		t.Errorf("NewList(nil) = %+v, %v", gotEmpty, err)
	}

	p1 := mustProject(t, "p", "one")
	p2 := mustProject(t, "q", "two")
	f1 := mustFollowed(t, "o/s", p2, p1)
	f2 := mustFollowed(t, "O/R", p1, p2)
	f3 := mustFollowed(t, "a/b", p1)

	if _, err := NewList([]Followed{{}}); !errors.Is(err, ErrFollowed) {
		t.Errorf("zero entry err = %v; want ErrFollowed", err)
	}
	if _, err := NewList([]Followed{
		mustFollowed(t, "o/r", p1),
		mustFollowed(t, "O/R", p2),
	}); !errors.Is(err, ErrFollowed) {
		t.Errorf("duplicate repo err = %v; want ErrFollowed", err)
	}

	input := []Followed{f1, f2, f3}
	list, err := NewList(input)
	if err != nil {
		t.Fatal(err)
	}
	input[0] = f3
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
	if got := list.ProjectIDs(); !slices.Equal(got, []string{"p", "q"}) {
		t.Errorf("ProjectIDs() = %v; want [p q]", got)
	}
	all := list.All()
	if len(all) != 3 || all[0].Repository().String() != "a/b" ||
		all[1].Repository().String() != "O/R" ||
		all[2].Repository().String() != "o/s" {
		t.Errorf("All() order = %+v", all)
	}
	all[0] = f1
	if list.All()[0].Repository().String() != "a/b" {
		t.Error("mutating All() return affected List")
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
