package poll

import (
	"io"
	"maps"
	"slices"
	"testing"
	"time"
)

const (
	fromAt  = "2026-12-26T10:00:00Z"
	afterAt = "2026-12-26T10:00:01Z"
	laterAt = "2026-12-26T11:00:00Z"
)

func at(t *testing.T, text string) time.Time {
	t.Helper()
	when, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return when
}

// TestNewAsking checks that newAsking asks for changes from an overlap before
// the last response, that a change of each followed thing counts from the
// later of that time and when zk began writing its changes down, and what a
// first poll asks with.
func TestNewAsking(t *testing.T) {
	current := Record{
		Asked:         at(t, laterAt),
		FollowedSince: map[string]time.Time{"p": at(t, fromAt)},
	}
	for name, c := range map[string]struct {
		responded, changedSince, from string
	}{
		"just after the first poll": {
			afterAt, "2026-12-26T09:00:01Z", fromAt,
		},
		"long after": {
			"2026-12-27T10:00:00Z", "2026-12-27T09:00:00Z",
			"2026-12-27T09:00:00Z",
		},
	} {
		last := Record{Responded: at(t, c.responded)}
		a := newAsking(current, last, []string{"p"})
		if !slices.Equal(a.names, []string{"p"}) ||
			!maps.Equal(a.from, map[string]time.Time{"p": at(t, c.from)}) ||
			!maps.Equal(a.followed, current.FollowedSince) ||
			!a.changedSince.Equal(at(t, c.changedSince)) ||
			!a.asked.Equal(current.Asked) {
			t.Error(name, a)
		}
	}
	if first := newAsking(Record{}, Record{}, nil); len(first.from) != 0 ||
		first.from == nil || !first.changedSince.IsZero() {
		t.Error("a first poll:", first)
	}
}

// TestSidesUseFollowKeys checks that trackerSide and forgeSide select the
// followed projects and repositories, the latter by their canonical keys.
func TestSidesUseFollowKeys(t *testing.T) {
	list := makeList(t,
		[3]string{"O/R", "p", "one"},
		[3]string{"a/b", "q", "two"},
	)
	snap, err := read(
		t.Context(), (&fakeFollowingStore{list: list}).Load,
		(&fakeStarted{}).Load, (&memStore{}).Load,
	)
	if err != nil {
		t.Fatal(err)
	}
	issuesSide := trackerSide(nil, "Issues")
	codeSide := forgeSide(nil, "Code")
	if !slices.Equal(issuesSide.names(snap), []string{"p", "q"}) ||
		!slices.Equal(issuesSide.keys(snap), []string{"p", "q"}) ||
		!slices.Equal(codeSide.names(snap), []string{"a/b", "O/R"}) ||
		!slices.Equal(codeSide.keys(snap), []string{"a/b", "o/r"}) ||
		issuesSide.title != "Issues" || codeSide.title != "Code" {
		t.Fatalf("unexpected sides: %+v", snap)
	}
}

// TestFollowedSince checks how FollowedSince is initialized, preserved across
// failures, cleared on unfollow, and reset after re-following during an outage.
func TestFollowedSince(t *testing.T) {
	var outcome *failure
	r, followed, st, _, _ := turned(t, time.Now(), func() *failure {
		return outcome
	})
	turn := func() map[string]time.Time {
		t.Helper()
		st.records.Tracker.Asked = time.Time{}
		if err := r.turn(t.Context()); err != nil {
			t.Fatal(err)
		}
		return st.records.Tracker.FollowedSince
	}
	first := turn()
	if len(first) != 1 || first["p"].IsZero() {
		t.Fatal(first)
	}
	if again := turn(); !again["p"].Equal(first["p"]) {
		t.Error("a second poll:", again)
	}
	outcome = &failure{reason: io.ErrUnexpectedEOF.Error()}
	if failed := turn(); !failed["p"].Equal(first["p"]) {
		t.Error("a failed poll:", failed)
	}
	followed.list = makeList(t)
	if removed := turn(); len(removed) != 0 {
		t.Error("removed:", removed)
	}
	followed.list = defaultList(t)
	if added := turn(); len(added) != 0 {
		t.Error("added during an outage:", added)
	}
	outcome = nil
	if back := turn(); back["p"].IsZero() || back["p"].Equal(first["p"]) {
		t.Error("responding again:", back)
	}
}
