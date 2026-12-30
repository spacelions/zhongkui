package linear

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
)

// ProjectsQuery asks the service which projects there are, and which of them
// the issues are in that link a repository's pull requests; zk dashboard add
// gets one.
type ProjectsQuery struct {
	client client.Client
	key    Key
}

// NewProjectsQuery returns a ProjectsQuery for the API at baseURL, which
// cmd/zk reads from the environment, that gets its key with key each time it
// asks.
func NewProjectsQuery(baseURL string, key Key) ProjectsQuery {
	return ProjectsQuery{client: client.New(baseURL), key: key}
}

// All returns all projects.
func (q ProjectsQuery) All(ctx context.Context) ([]tracker.Project, error) {
	key, err := q.key(ctx)
	if err != nil {
		return nil, err
	}
	kept, err := q.client.Projects(ctx, key)
	projects := make([]tracker.Project, 0, len(kept))
	for _, p := range kept {
		projects = append(projects, tracker.Project(p))
	}
	return projects, err
}

// Linking returns the issues that link a pull request of repository, which
// must have two segments (owner/name): each one's project, by the issue's ID.
func (q ProjectsQuery) Linking(
	ctx context.Context, repository sharedkernel.Repository,
) (map[string]tracker.Project, error) {
	if len(repository.Segments()) != 2 {
		return nil, errors.New(
			"asking Linear which issues link the pull requests: " +
				"invalid repository",
		)
	}
	key, err := q.key(ctx)
	if err != nil {
		return nil, err
	}
	kept, err := q.client.LinkingIssues(ctx, key, repository.String())
	projects := make(map[string]tracker.Project, len(kept))
	for issue, p := range kept {
		projects[issue] = tracker.Project(p)
	}
	return projects, err
}
