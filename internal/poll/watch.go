package poll

import (
	"context"
	"maps"
	"time"
)

// How often the background service polls each outside service.
const (
	TrackerInterval = 2 * time.Minute
	ForgeInterval   = time.Minute
)

// overlap is how far before the last response a question about changes
// starts, so that clocks that differ a little lose nothing.
const overlap = time.Hour

// asking is what one poll of an outside service asks with.
type asking struct {
	// names are what zk follows of the service, each once: the tracker's
	// projects, or the forge's repositories.
	names []string
	// from has, by key, the time from which a change of each followed thing
	// counts, and followed since when zk writes its changes down. A thing
	// that from does not have is polled for the first time, and gives no
	// change.
	from     map[string]time.Time
	followed map[string]time.Time
	// changedSince is from when to ask for changes, or zero before the first
	// response; asked is when the poll began.
	changedSince time.Time
	asked        time.Time
}

// ask asks an outside service as a says, keeping what it brought. It returns
// why the service gave no response, or nil; its error is one of reading or
// keeping what is kept.
type ask func(ctx context.Context, a asking) (*failure, error)

// side describes one outside service as a loop polls it.
type side struct {
	title    string
	interval time.Duration
	last     func(snapshot) Record
	names    func(snapshot) []string
	keys     func(snapshot) []string
	ask      ask
}

// trackerSide is the tracker, labeled title, asked with a about the followed
// projects.
func trackerSide(a ask, title string) side {
	projects := func(s snapshot) []string { return s.projects }
	return side{
		title:    title,
		interval: TrackerInterval,
		last:     func(s snapshot) Record { return s.tracker },
		names:    projects,
		keys:     projects,
		ask:      a,
	}
}

// forgeSide is the forge, labeled title, asked with a about the followed
// repositories, using the canonical keys owned by the shared kernel (via
// internal/follow).
func forgeSide(a ask, title string) side {
	return side{
		title:    title,
		interval: ForgeInterval,
		last:     func(s snapshot) Record { return s.forge },
		names:    func(s snapshot) []string { return s.repositories },
		keys:     func(s snapshot) []string { return s.repositoryKeys },
		ask:      a,
	}
}

// newAsking builds what the poll of current, made after last, asks with.
// Changes are asked for from an overlap before last's response, or from the
// zero time before the first response; a change of each followed thing counts
// from the later of that time and when zk began writing its changes down.
func newAsking(current, last Record, names []string) asking {
	var changedSince time.Time
	if !last.Responded.IsZero() {
		changedSince = last.Responded.Add(-overlap)
	}
	from := make(map[string]time.Time, len(current.FollowedSince))
	for key, followed := range current.FollowedSince {
		from[key] = followed
		if followed.Before(changedSince) {
			from[key] = changedSince
		}
	}
	return asking{
		names:        names,
		from:         from,
		followed:     current.FollowedSince,
		changedSince: changedSince,
		asked:        current.Asked,
	}
}

// stillFollowed keeps only the entries of since whose keys remain in keys.
func stillFollowed(
	since map[string]time.Time, keys []string,
) map[string]time.Time {
	kept := map[string]time.Time{}
	for _, key := range keys {
		if at, ok := since[key]; ok {
			kept[key] = at
		}
	}
	return kept
}

// followedFrom returns a copy of since with at recorded for each key not
// already present.
func followedFrom(
	since map[string]time.Time, keys []string, at time.Time,
) map[string]time.Time {
	all := map[string]time.Time{}
	maps.Copy(all, since)
	for _, key := range keys {
		if _, ok := all[key]; !ok {
			all[key] = at
		}
	}
	return all
}
