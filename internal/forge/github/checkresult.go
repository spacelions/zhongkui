package github

import (
	"context"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
)

// CheckResults writes finished check results on GitHub commits using CI's
// token. Use NewCheckResults; the zero value returns an error without
// panicking or fetching a token.
type CheckResults struct {
	client client.Client
}

// NewCheckResults returns a CheckResults writer for the GitHub API at
// baseURL, on CI's token.
func NewCheckResults(baseURL string) CheckResults {
	return CheckResults{client: client.New(baseURL)}
}

// Write posts result on repository as a completed check run. A repository
// that is not owner/name gives an error that wraps forge.ErrRepository.
func (w CheckResults) Write(
	ctx context.Context, repository string, result forge.CheckResult,
) error {
	conclusion := "failure"
	if result.Passed {
		conclusion = "success"
	}
	return w.client.CreateCheckRun(ctx, repository, client.GitHubCheckRun{
		Name: result.Name, HeadSHA: result.HeadSHA,
		Status: "completed", Conclusion: conclusion,
		Output: client.GitHubOutput{
			Title: result.Title, Summary: result.Summary,
		},
	})
}
