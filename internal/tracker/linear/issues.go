package linear

import (
	"context"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/storage"
)

// Issues reads the issues that Linear kept, in zk's words; the review runner
// and the dashboard get one.
type Issues struct {
	store store.Store
}

// NewIssues returns an Issues that reads what s keeps.
func NewIssues(s store.Store) Issues {
	return Issues{store: s}
}

// Open returns the kept open issues of projects. With no project it reads
// nothing.
func (q Issues) Open(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error) {
	return q.read(ctx, projects, storage.Open)
}

// All returns the kept issues of projects, open or not, by ID. With no
// project it reads nothing.
func (q Issues) All(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error) {
	return q.read(ctx, projects, storage.All)
}

// read returns the issues of projects that kept reads, in zk's words, and
// none without asking when there is no project.
func (q Issues) read(
	ctx context.Context, projects []string,
	kept func(
		context.Context, store.Store, []string,
	) ([]response.LinearIssue, error),
) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	issues, err := kept(ctx, q.store, projects)
	if err != nil {
		return nil, err
	}
	return translateIssues(issues)
}
