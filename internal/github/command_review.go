package github

import (
	"context"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
)

// ReviewCommand posts one comment-only review on a pull request. No part gets
// one until zk posts its reviews.
type ReviewCommand struct {
	client client.Client
}

// NewReviewCommand returns a ReviewCommand for the API at baseURL, on the
// background service's token.
func NewReviewCommand(baseURL string) ReviewCommand {
	return ReviewCommand{client: client.NewForService(baseURL)}
}

// Run posts body as a comment-only review of commit on repository's pull
// request number.
func (w ReviewCommand) Run(
	ctx context.Context, repository string, number int, commit, body string,
) (Posted, error) {
	created, err := w.client.CreateReview(ctx, repository, number, commit, body)
	return Posted{ID: created.ID, URL: created.URL}, err
}
