package sharedkernel

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestParseRepositoryValid(t *testing.T) {
	cases := []struct {
		raw      string
		wantKey  string
		wantSegs []string
	}{
		{"Owner/My.Repo_1", "owner/my.repo_1", []string{"Owner", "My.Repo_1"}},
		{"owner/.config", "owner/.config", []string{"owner", ".config"}},
		{"owner/.-a", "owner/.-a", []string{"owner", ".-a"}},
		{"owner/..a", "owner/..a", []string{"owner", "..a"}},
		{"-a/-b", "-a/-b", []string{"-a", "-b"}},
		{"org/group/sub/repo", "org/group/sub/repo", []string{"org", "group", "sub", "repo"}},
	}
	for _, tc := range cases {
		got, err := ParseRepository(tc.raw)
		if err != nil {
			t.Fatalf("ParseRepository(%q) unexpected error: %v", tc.raw, err)
		}
		if got.String() != tc.raw {
			t.Errorf("String() = %q, want %q", got.String(), tc.raw)
		}
		if got.Key() != tc.wantKey {
			t.Errorf("Key() = %q, want %q", got.Key(), tc.wantKey)
		}
		if got.IsZero() {
			t.Errorf("ParseRepository(%q).IsZero() = true", tc.raw)
		}
		segs := got.Segments()
		if !slices.Equal(segs, tc.wantSegs) {
			t.Errorf("Segments() = %q, want %q", segs, tc.wantSegs)
		}
		// Mutating the returned slice must not affect the value object.
		segs[0] = "changed"
		if !slices.Equal(got.Segments(), tc.wantSegs) {
			t.Errorf("Segments() aliased internal state: %q", got.Segments())
		}
	}

	var zero Repository
	if zero.String() != "" || zero.Key() != "" || zero.Segments() != nil ||
		!zero.IsZero() {
		t.Errorf("zero Repository = (%q, %q, %q, %t)",
			zero.String(), zero.Key(), zero.Segments(), zero.IsZero())
	}
}

func TestParseRepositoryRejected(t *testing.T) {
	const sentinel = "secret-input"
	invalid := []string{
		"",
		"owner",
		"owner/",
		"/repo",
		"a//b",
		"a/b/",
		"/a/b",
		"./repo",
		"../repo",
		"owner/.",
		"owner/..",
		"owner/...",
		"a/.../b",
		"owner/na me",
		"owner/repo?x",
		"owner/repo\n",
		"owner/repo\x00",
		"owner/中文",
		sentinel,
	}
	for _, raw := range invalid {
		got, err := ParseRepository(raw)
		if !errors.Is(err, ErrRepository) {
			t.Errorf("ParseRepository(%q) err = %v, want ErrRepository", raw, err)
		}
		if got != (Repository{}) {
			t.Errorf("ParseRepository(%q) returned non-zero %+v", raw, got)
		}
		if strings.Contains(err.Error(), sentinel) {
			t.Errorf("ParseRepository leaked raw input in error: %v", err)
		}
	}
}

func TestRepositoryEqualAndCompare(t *testing.T) {
	upper, err := ParseRepository("Owner/Repo")
	if err != nil {
		t.Fatal(err)
	}
	lower, err := ParseRepository("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	other, err := ParseRepository("alpha/beta")
	if err != nil {
		t.Fatal(err)
	}
	nested, err := ParseRepository("Owner/Group/Repo")
	if err != nil {
		t.Fatal(err)
	}
	var zero Repository

	if !upper.Equal(lower) || !zero.Equal(Repository{}) {
		t.Error("Equal returned false for matching values")
	}
	if upper.Equal(other) || zero.Equal(lower) {
		t.Error("Equal returned true for distinct values")
	}

	if got := upper.Compare(lower); got >= 0 {
		t.Errorf("Compare(Owner/Repo, owner/repo) = %d, want < 0", got)
	}
	if got := lower.Compare(upper); got <= 0 {
		t.Errorf("Compare(owner/repo, Owner/Repo) = %d, want > 0", got)
	}
	upperCopy, err := ParseRepository("Owner/Repo")
	if err != nil {
		t.Fatal(err)
	}
	if got := upper.Compare(upperCopy); got != 0 {
		t.Errorf("Compare(same) = %d, want 0", got)
	}

	items := []Repository{lower, nested, upper, other}
	slices.SortFunc(items, func(a, b Repository) int { return a.Compare(b) })
	want := []string{"alpha/beta", "Owner/Group/Repo", "Owner/Repo", "owner/repo"}
	var got []string
	for _, r := range items {
		got = append(got, r.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("sorted = %q, want %q", got, want)
	}
}
