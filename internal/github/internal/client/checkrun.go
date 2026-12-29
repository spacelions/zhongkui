package client

import (
	"context"
	"fmt"
	"net/http"
)

// GitHubCheckRun is a check result on one commit, with the fields that GitHub's
// API names. Only GitHub Apps can create check runs, so a person's token
// cannot. But any App allowed to write checks can, GitHub Actions' own
// token included: what keeps a check run from being faked is the ruleset,
// which requires the check from the zhongkui App.
type GitHubCheckRun struct {
	// Name names the check. A ruleset can require a check by its name.
	Name string `json:"name"`
	// HeadSHA is the commit's full SHA.
	HeadSHA string `json:"head_sha"`
	// Status is completed when the check has finished.
	Status string `json:"status"`
	// Conclusion is how a completed check ended, such as success or
	// failure.
	Conclusion string       `json:"conclusion"`
	Output     GitHubOutput `json:"output"`
}

// GitHubOutput is what a check run shows: a title of one line, and a summary in
// Markdown.
type GitHubOutput struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
}

// CreateCheckRun creates run in repo, owner/name on GitHub.
func (c Client) CreateCheckRun(
	ctx context.Context, repo string, run GitHubCheckRun,
) error {
	if _, err := c.post(
		ctx, repo, "/check-runs", http.StatusCreated, run,
	); err != nil {
		return fmt.Errorf("creating the check run: %w", err)
	}
	return nil
}
