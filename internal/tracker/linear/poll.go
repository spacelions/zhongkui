package linear

import (
	"context"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// IssueStore reads and saves translated tracker issues and changes for Poll.
type IssueStore interface {
	Open(ctx context.Context, projects []string) ([]tracker.Issue, error)
	ByID(ctx context.Context, ids []string) ([]tracker.Issue, error)
	Save(
		ctx context.Context, issues []tracker.Issue,
		changes []tracker.Change, asked time.Time,
	) error
}

// Poll asks Linear for updates, translates responses immediately, computes
// domain changes, and persists the round through IssueStore. Use NewPoll; the
// zero value can do nothing.
type Poll struct {
	client client.Client
	key    Key
	store  IssueStore
}

// NewPoll returns a Poll for the API at baseURL, which cmd/zk reads from the
// environment, reading its key with key once per round and persisting through
// store.
func NewPoll(baseURL string, key Key, store IssueStore) Poll {
	return Poll{client: client.New(baseURL), key: key, store: store}
}

// Run asks Linear about req's projects, compares translated issues with what
// was kept, and saves the issues and changes atomically. It returns failure,
// why Linear gave no response (including a missing key or invalid payload), or
// err, a failure reading or saving in store.
func (p Poll) Run(
	ctx context.Context, req tracker.Poll,
) (failure *tracker.Failure, err error) {
	open, err := p.store.Open(ctx, req.Projects)
	if err != nil {
		return nil, err
	}
	openIDs := make([]string, 0, len(open))
	for _, iss := range open {
		openIDs = append(openIDs, iss.ID())
	}
	key, why := p.key(ctx)
	if why != nil {
		return failed(why), nil
	}
	result, why := p.client.Query(ctx, key, client.Poll{
		Projects: req.Projects, ChangedSince: req.ChangedSince, OpenIDs: openIDs,
	})
	if why != nil {
		return failed(why), nil
	}
	came, err := translateIssues(result.Issues)
	if err != nil {
		return failed(err), nil
	}
	if len(result.DeletedIDs) > 0 {
		archivedAt := time.Now().UTC()
		for _, gone := range open {
			if slices.Contains(result.DeletedIDs, gone.ID()) {
				came = append(came, gone.WithArchivedAt(archivedAt))
			}
		}
	}
	cameIDs := make([]string, 0, len(came))
	for _, iss := range came {
		cameIDs = append(cameIDs, iss.ID())
	}
	kept, err := p.store.ByID(ctx, cameIDs)
	if err != nil {
		return nil, err
	}
	var history map[string][]response.LinearHistoryEntry
	needed := tracker.HistoryNeeded(kept, came, req.From)
	if len(needed) > 0 {
		history, why = p.client.Histories(ctx, key, needed)
		if why != nil {
			return failed(why), nil
		}
	}
	changed := tracker.Changes(kept, came, translateHistory(history), req.From)
	return nil, p.store.Save(ctx, came, changed, req.Asked)
}
