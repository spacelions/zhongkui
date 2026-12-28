package github

import (
	"context"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
)

// ErrRepository is wrapped by the error for a repository that is not
// owner/name.
var ErrRepository = client.ErrRepository

// CheckRunCommand writes a check result on a commit. Only zk verdict gets one.
type CheckRunCommand struct {
	client client.Client
}

// NewCheckRunCommand returns a CheckRunCommand for the API at baseURL, on CI's
// token.
func NewCheckRunCommand(baseURL string) CheckRunCommand {
	return CheckRunCommand{client: client.New(baseURL)}
}

// Run writes result on repository, as a check run.
func (w CheckRunCommand) Run(
	ctx context.Context, repository string, result CheckResult,
) error {
	return w.client.CreateCheckRun(ctx, repository, client.CheckRun{
		Name: result.Name, HeadSHA: result.HeadSHA,
		Status: result.Status, Conclusion: result.Conclusion,
		Output: client.Output{Title: result.Title, Summary: result.Summary},
	})
}
