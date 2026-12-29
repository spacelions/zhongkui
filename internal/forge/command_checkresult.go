package forge

import (
	"context"

	"github.com/spacelions/zhongkui/internal/forge/internal/client"
)

// ErrRepository is wrapped by the error for a repository that is not
// owner/name.
var ErrRepository = client.ErrRepository

// CheckResultCommand writes a check result on a commit. Only zk verdict gets
// one.
type CheckResultCommand struct {
	client client.Client
}

// NewCheckResultCommand returns a CheckResultCommand for the API at baseURL,
// on CI's token.
func NewCheckResultCommand(baseURL string) CheckResultCommand {
	return CheckResultCommand{client: client.New(baseURL)}
}

// Run writes result on repository, as a check that has finished.
func (w CheckResultCommand) Run(
	ctx context.Context, repository string, result CheckResult,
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
