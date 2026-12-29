package following

import (
	"context"
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/store"
)

// opened returns the store in a home of its own, open.
func opened(t *testing.T) store.Store {
	t.Helper()
	s := store.New(t.TempDir())
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestFollowAndRead checks that what FollowCommand makes zk follow is what
// FollowedQuery tells, that nothing followed is no list at all, and that
// unfollowing ends it.
func TestFollowAndRead(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	follow, followed := NewFollowCommand(s), NewFollowedQuery(s)
	if got, err := followed.Now(ctx); got != nil || err != nil {
		t.Error("nothing followed:", got, err)
	}
	want := Following{
		{Repository: "o/r", Project: "p", Name: "one"},
		{Repository: "o/r", Project: "q", Name: "two"},
	}
	err := follow.Follow(ctx, "o/r", want)
	got, readErr := followed.Now(ctx)
	if err != nil || readErr != nil || !slices.Equal(got, want) {
		t.Error("followed:", got, err, readErr)
	}
	err = follow.Unfollow(ctx, "O/R")
	got, readErr = followed.Now(ctx)
	if err != nil || readErr != nil || got != nil {
		t.Error("unfollowed:", got, err, readErr)
	}
}

// TestReadFails checks that a store that cannot be read fails Now, and
// returns nothing.
func TestReadFails(t *testing.T) {
	s := opened(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := NewFollowedQuery(s).Now(ctx); got != nil || err == nil {
		t.Error("read with a canceled context:", got, err)
	}
}

// TestFollowedOnce checks that each followed project is named once, and each
// followed repository once whatever its case, both sorted, and that a
// repository is followed whatever its case.
func TestFollowedOnce(t *testing.T) {
	var none Following
	if len(none.Projects()) != 0 || len(none.Repositories()) != 0 ||
		none.Follows("o/r") {
		t.Error("nothing followed:", none.Projects(), none.Repositories())
	}
	following := Following{
		{Repository: "o/s", Project: "q"},
		{Repository: "o/s", Project: "p"},
		{Repository: "o/r", Project: "p"},
		{Repository: "O/R", Project: "q"},
	}
	if got := following.Projects(); !slices.Equal(got, []string{"p", "q"}) {
		t.Error("Projects:", got)
	}
	if got := following.Repositories(); !slices.Equal(got, []string{"O/R", "o/s"}) {
		t.Error("Repositories:", got)
	}
	if !following.Follows("O/s") || following.Follows("o/t") {
		t.Error("Follows")
	}
}
