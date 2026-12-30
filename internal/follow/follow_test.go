package follow

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

func mustEntry(t *testing.T, repository, project, name string) Entry {
	t.Helper()
	entry, err := NewEntry(repository, project, name)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestParseRepositoryAndNewEntry(t *testing.T) {
	for _, valid := range []string{"o/r", "O/R", "a/b/c", ".config/repo"} {
		repo, err := ParseRepository(valid)
		if err != nil || repo.String() != valid {
			t.Errorf("ParseRepository(%q) = %q, %v", valid, repo, err)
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
		repo, err := ParseRepository(bad)
		if err == nil || repo.String() != "" ||
			!errors.Is(err, sharedkernel.ErrRepository) ||
			!strings.Contains(err.Error(), wantQuoted) {
			t.Errorf("ParseRepository(%q) = %q, %v; want wrapped error naming %s",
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
	if len(none.Projects()) != 0 || len(none.Repositories()) != 0 ||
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
	if got := list.Repositories(); !slices.Equal(
		got, []string{"a/b", "O/R", "o/s"},
	) {
		t.Errorf("Repositories() = %v, want [a/b O/R o/s]", got)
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
