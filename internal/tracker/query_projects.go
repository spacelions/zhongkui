package tracker

import (
	"context"

	"github.com/spacelions/zhongkui/internal/tracker/internal/client"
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
func (q ProjectsQuery) All(ctx context.Context) ([]Project, error) {
	key, err := q.key(ctx)
	if err != nil {
		return nil, err
	}
	kept, err := q.client.Projects(ctx, key)
	projects := make([]Project, 0, len(kept))
	for _, p := range kept {
		projects = append(projects, Project(p))
	}
	return projects, err
}

// Linking returns the issues that link a pull request of repository, which
// is owner/name: each one's project, by the issue's ID.
func (q ProjectsQuery) Linking(
	ctx context.Context, repository string,
) (map[string]Project, error) {
	key, err := q.key(ctx)
	if err != nil {
		return nil, err
	}
	kept, err := q.client.LinkingIssues(ctx, key, repository)
	projects := make(map[string]Project, len(kept))
	for issue, p := range kept {
		projects[issue] = Project(p)
	}
	return projects, err
}
