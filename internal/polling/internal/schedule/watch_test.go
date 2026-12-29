package schedule

import (
	"io"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// The time from which the changes of these tests count, and times about it.
const (
	from  = "2026-12-26T10:00:00Z"
	after = "2026-12-26T10:00:01Z"
	later = "2026-12-26T11:00:00Z"
)

// at returns the time that text says.
func at(t *testing.T, text string) time.Time {
	t.Helper()
	when, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return when
}

// TestFrom checks from when a change counts: the later of the first poll and an
// hour before the last response, and not at all before a first poll.
func TestFrom(t *testing.T) {
	poll := storage.Poll{
		Asked:         at(t, later),
		FollowedSince: map[string]time.Time{"p": at(t, from)},
	}
	for name, c := range map[string]struct {
		answered, want string
	}{
		"just after the first poll": {after, from},
		"long after":                {"2026-12-27T10:00:00Z", "2026-12-27T09:00:00Z"},
	} {
		w := watching(poll, storage.Poll{Responded: at(t, c.answered)})
		got, ok := w.from("p")
		if _, other := w.from("q"); !ok || other || !got.Equal(at(t, c.want)) {
			t.Error(name, got, ok, other)
		}
	}
}

// TestAsking checks what a poll asks with: the names, from when each
// followed thing's changes count and since when it is followed, from an
// hour before the last response, and when the poll began.
func TestAsking(t *testing.T) {
	poll := storage.Poll{
		Asked:         at(t, later),
		FollowedSince: map[string]time.Time{"p": at(t, from)},
	}
	last := storage.Poll{Responded: at(t, "2026-12-27T10:00:00Z")}
	a := asking(poll, last, []string{"p"})
	if !slices.Equal(a.Names, []string{"p"}) ||
		!maps.Equal(a.From, map[string]time.Time{
			"p": at(t, "2026-12-27T09:00:00Z"),
		}) || !maps.Equal(a.Followed, poll.FollowedSince) ||
		!a.ChangedSince.Equal(at(t, "2026-12-27T09:00:00Z")) ||
		!a.Asked.Equal(poll.Asked) {
		t.Error(a)
	}
	if first := asking(storage.Poll{}, storage.Poll{}, nil); len(first.From) !=
		0 || first.From == nil || !first.ChangedSince.IsZero() {
		t.Error("a first poll:", first)
	}
}

// TestSides checks what each side asks about, the keys of what it follows,
// the forge's in lower case, its row, and what people call it.
func TestSides(t *testing.T) {
	k := storage.Kept{
		Projects: []string{"p", "q"}, Repositories: []string{"O/R", "a/b"},
	}
	lin, hub := TrackerSide(nil, "Linear"), ForgeSide(nil, "GitHub")
	if !slices.Equal(lin.names(k), k.Projects) ||
		!slices.Equal(lin.keys(k), k.Projects) ||
		!slices.Equal(hub.names(k), k.Repositories) ||
		!slices.Equal(hub.keys(k), []string{"o/r", "a/b"}) ||
		lin.Row() != storage.Tracker || hub.Row() != storage.Forge ||
		lin.title != "Linear" || hub.title != "GitHub" {
		t.Error(lin.keys(k), hub.keys(k), lin.Row(), hub.Row(), lin.title,
			hub.title)
	}
}

// TestFollowedSince checks that a first poll gives each thing its time, that a
// later one and a failed one keep it, and that one that is removed and added
// again, also while the service gives no response, gets a first poll.
func TestFollowedSince(t *testing.T) {
	var outcome *Failure
	l, m, _, _ := turned(t, time.Now(), func() *Failure { return outcome })
	turn := func() map[string]time.Time {
		t.Helper()
		// A poll is due again.
		m.kept.Tracker.Asked = time.Time{}
		if err := l.turn(t.Context()); err != nil {
			t.Fatal(err)
		}
		return m.kept.Tracker.FollowedSince
	}
	first := turn()
	if len(first) != 1 || first["p"].IsZero() {
		t.Fatal(first)
	}
	if again := turn(); !again["p"].Equal(first["p"]) {
		t.Error("a second poll:", again)
	}
	outcome = &Failure{Reason: io.ErrUnexpectedEOF.Error()}
	if failed := turn(); !failed["p"].Equal(first["p"]) {
		t.Error("a failed poll:", failed)
	}
	m.follow()
	if removed := turn(); len(removed) != 0 {
		t.Error("removed:", removed)
	}
	m.follow(one...)
	if added := turn(); len(added) != 0 {
		t.Error("added during an outage:", added)
	}
	outcome = nil
	if back := turn(); back["p"].IsZero() || back["p"].Equal(first["p"]) {
		t.Error("responding again:", back)
	}
}
