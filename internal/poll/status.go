package poll

import (
	"context"
	"errors"
	"slices"
	"time"
)

// Progress is how far the background service's polls have come.
type Progress struct {
	// Polled is whether the background service that started last has polled
	// each outside service for all that zk follows now, whether it responded
	// or not.
	Polled bool
	// Outages are the services whose last poll got no response, the tracker
	// first.
	Outages []Outage
}

// Outage is an outside service whose last poll got no response.
type Outage struct {
	// Service is what people call it, and Failure why it gave no response.
	Service string
	Failure string
	// Forge is whether it is the forge rather than the tracker.
	Forge bool
	// Responded is when it last responded, or zero when it never did.
	Responded time.Time
	// Redirected is whether it sent zk elsewhere, which zk does not follow.
	Redirected bool
}

// Standing is how what zk knows from one outside service stands, for the
// review runner.
type Standing struct {
	// Service is what people call it.
	Service string
	// Current is whether the background service that started last polled it
	// for all that zk follows now, and it responded.
	Current bool
	// Failure is why it gave no response, or "", and Until when it said to
	// ask again, or zero.
	Failure string
	Until   time.Time
}

// Standings holds the standing of each outside service.
type Standings struct {
	Tracker, Forge Standing
}

// Status derives poll progress and per-service standings from live followed
// state, the background service's start time and stored poll history. Use
// NewStatus; the zero value fails closed.
type Status struct {
	followed       LoadFollowing
	started        LoadStarted
	history        LoadHistory
	trackerService string
	forgeService   string
}

// NewStatus returns a Status reading from loadFollowing, loadStarted and
// loadHistory, labeling the tracker and forge with trackerService and
// forgeService.
func NewStatus(
	loadFollowing LoadFollowing, loadStarted LoadStarted,
	loadHistory LoadHistory, trackerService, forgeService string,
) Status {
	return Status{
		followed:       loadFollowing,
		started:        loadStarted,
		history:        loadHistory,
		trackerService: trackerService,
		forgeService:   forgeService,
	}
}

// Progress reports whether the background service that started last has polled
// what zk follows now, and each service whose last poll got no response.
func (s Status) Progress(ctx context.Context) (Progress, error) {
	kept, err := s.snapshot(ctx)
	if err != nil {
		return Progress{}, err
	}
	progress := Progress{Polled: polled(kept)}
	for _, entry := range []struct {
		service string
		forge   bool
		record  Record
	}{
		{s.trackerService, false, kept.tracker},
		{s.forgeService, true, kept.forge},
	} {
		if entry.record.Failure != "" {
			progress.Outages = append(progress.Outages, Outage{
				Service:    entry.service,
				Forge:      entry.forge,
				Failure:    entry.record.Failure,
				Responded:  entry.record.Responded,
				Redirected: entry.record.Redirected,
			})
		}
	}
	return progress, nil
}

// Standings returns the standing of the tracker and of the forge.
func (s Status) Standings(ctx context.Context) (Standings, error) {
	kept, err := s.snapshot(ctx)
	if err != nil {
		return Standings{}, err
	}
	standing := func(service string, r Record) Standing {
		return Standing{
			Service: service,
			Current: current(kept, r),
			Failure: r.Failure,
			Until:   r.Until,
		}
	}
	return Standings{
		Tracker: standing(s.trackerService, kept.tracker),
		Forge:   standing(s.forgeService, kept.forge),
	}, nil
}

func (s Status) snapshot(ctx context.Context) (snapshot, error) {
	if s.followed == nil || s.started == nil || s.history == nil ||
		s.trackerService == "" || s.forgeService == "" {
		return snapshot{}, errors.New("poll status is not configured")
	}
	return read(ctx, s.followed, s.started, s.history)
}

// polled reports whether the background service that started last has polled
// both outside services for all that zk follows now, whether they responded
// or not.
func polled(k snapshot) bool {
	return polledNow(k, k.tracker) && polledNow(k, k.forge)
}

// current reports whether what zk knows from r counts: the background service
// that started last polled it for all that zk follows now, and it responded.
func current(k snapshot, r Record) bool {
	return polledNow(k, r) && r.Failure == "" && !r.Responded.IsZero()
}

// polledNow reports whether r belongs to the background service that started
// last and matches all that zk follows now.
func polledNow(k snapshot, r Record) bool {
	return !k.started.IsZero() && r.Started.Equal(k.started) &&
		slices.Equal(r.Following, k.following)
}
