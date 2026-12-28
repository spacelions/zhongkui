package linear

import (
	"context"
	"errors"
)

// ProjectsQuery asks Linear which projects there are, and which of them the
// issues are in that link a repository's pull requests; zk dashboard add gets
// one.
type ProjectsQuery struct {
	client Client
	key    Key
}

// NewProjectsQuery returns a ProjectsQuery for the API at baseURL, the value
// of LINEAR_API_URL, that gets its key with key each time it asks.
func NewProjectsQuery(baseURL string, key Key) ProjectsQuery {
	return ProjectsQuery{client: New(baseURL), key: key}
}

// All returns all projects.
func (q ProjectsQuery) All(ctx context.Context) ([]Project, error) {
	key, err := q.getKey(ctx)
	if err != nil {
		return nil, err
	}
	return q.client.Projects(ctx, key)
}

// Linking returns the issues that link a pull request of repository, which
// is owner/name: each one's project, by the issue's ID.
func (q ProjectsQuery) Linking(
	ctx context.Context, repository string,
) (map[string]Project, error) {
	key, err := q.getKey(ctx)
	if err != nil {
		return nil, err
	}
	return q.client.LinkingIssues(ctx, key, repository)
}

// getKey returns the key, with the error of key as it is.
func (q ProjectsQuery) getKey(ctx context.Context) (string, error) {
	if q.key == nil {
		return "", errors.New(
			"the Linear projects query was not made with NewProjectsQuery",
		)
	}
	return q.key(ctx)
}
