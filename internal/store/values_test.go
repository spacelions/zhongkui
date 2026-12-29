package store

import (
	"slices"
	"testing"
)

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table issues; --`

// TestOddValues checks that values with quotes, ?, --, ; and a NUL byte are
// kept in what zk follows, a poll and a change, and found whole. The storage
// rooms' own tests check the same of issues and pull requests.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	repository, project := "o/r"+odd, "p"+odd
	following := []Followed{
		{Repository: repository, Project: project, Name: odd},
	}
	err := s.Follow(ctx, repository, following)
	if err == nil {
		err = s.KeepPoll(ctx, Linear,
			Poll{Following: following, Failure: odd + "\x00"})
	}
	if err != nil {
		t.Fatal(err)
	}
	state, err := ReadState(ctx, s)
	if err != nil || !slices.Equal(state.Following, following) ||
		!slices.Equal(state.Linear.Following, following) ||
		state.Linear.Failure != odd+"\x00" {
		t.Error("read:", state, err)
	}
	checkOddChange(t, s)
	checkNoNUL(t, s)
}

// checkOddChange checks that a change keeps the odd text, without its NUL bytes
// in the columns with text by others.
func checkOddChange(t *testing.T, s Store) {
	t.Helper()
	text := odd + "\x00 after"
	err := s.Keep(t.Context(), ChangeWrite([]Change{{
		Service: Linear, Item: "a" + odd, Kind: "title",
		Old: text, New: text, Who: text, Link: text,
	}}))
	got := column(t, s.db, `select item || kind || old_value || new_value ||
		who || link from changes`)
	left := odd + " after"
	want := "a" + odd + "title" + left + left + left + left
	if err != nil || !slices.Equal(got, []string{want}) {
		t.Errorf("a change: %q, %v", got, err)
	}
}

// checkNoNUL checks that a NUL byte in a change's item, which the database
// finds the change by, is refused, not cut off: nothing is written.
func checkNoNUL(t *testing.T, s Store) {
	t.Helper()
	err := s.Keep(t.Context(),
		ChangeWrite([]Change{{Service: Linear, Item: "c\x00"}}))
	const items = `select item from changes`
	if kept := column(t, s.db, items); err == nil || len(kept) != 1 {
		t.Error("a NUL went through:", kept, err)
	}
}
