package following

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

func assertBadRepo(t *testing.T, err error, raw string) {
	t.Helper()
	if !errors.Is(err, sharedkernel.ErrRepository) {
		t.Fatalf("err = %v, want sharedkernel.ErrRepository", err)
	}
	if !strings.Contains(err.Error(), strconv.Quote(raw)) {
		t.Errorf("err = %q, want quoted %q", err.Error(), strconv.Quote(raw))
	}
	if strings.ContainsAny(err.Error(), "\n\x1b") {
		t.Errorf("err = %q contains raw newline or escape", err.Error())
	}
}

// TestParseRepositoryAndNewFollowed checks that valid repository names
// (including 3+ segments) are accepted, and empty, single-segment, dot-only,
// and control-character inputs fail with sharedkernel.ErrRepository and safely
// escaped text.
func TestParseRepositoryAndNewFollowed(t *testing.T) {
	for _, raw := range []string{"o/r", "O/R", "a/b/c"} {
		repo, err := ParseRepository(raw)
		if err != nil || repo.String() != raw {
			t.Errorf("ParseRepository(%q) = (%q, %v)", raw, repo, err)
		}
		entry, err := NewFollowed(raw, "p", "one")
		if err != nil || entry.Repository.String() != raw ||
			entry.Project != "p" || entry.Name != "one" {
			t.Errorf("NewFollowed(%q) = (%+v, %v)", raw, entry, err)
		}
	}
	for _, bad := range []string{"", "bad name", "o/..", "o/r\nforged\x1b[2J"} {
		if _, err := ParseRepository(bad); err == nil {
			t.Errorf("ParseRepository(%q) succeeded", bad)
		} else {
			assertBadRepo(t, err, bad)
		}
		if _, err := NewFollowed(bad, "p", "one"); err == nil {
			t.Errorf("NewFollowed(%q) succeeded", bad)
		} else {
			assertBadRepo(t, err, bad)
		}
	}
}

// TestFollowedOnce checks that each followed project is named once, and each
// followed repository once whatever its case, both sorted with deterministic
// tie-breaking, and that Follows matches case-insensitively and returns false
// for malformed queries.
func TestFollowedOnce(t *testing.T) {
	var none Following
	if len(none.Projects()) != 0 || len(none.Repositories()) != 0 ||
		none.Follows("o/r") {
		t.Error("nothing followed:", none.Projects(), none.Repositories())
	}
	must := func(repo, project string) Followed {
		t.Helper()
		entry, err := NewFollowed(repo, project, "")
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	following := Following{
		must("o/s", "q"),
		must("o/s", "p"),
		must("o/r", "p"),
		must("O/R", "q"),
	}
	if got := following.Projects(); !slices.Equal(got, []string{"p", "q"}) {
		t.Error("Projects:", got)
	}
	if got := following.Repositories(); !slices.Equal(got, []string{"O/R", "o/s"}) {
		t.Error("Repositories:", got)
	}
	if !following.Follows("O/s") || following.Follows("o/t") ||
		following.Follows("bad name") || following.Follows("") {
		t.Error("Follows")
	}
}
