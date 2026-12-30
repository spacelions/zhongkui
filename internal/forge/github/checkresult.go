package github

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
)

// CheckResultWriter writes a finished check result on a commit using CI's
// GitHub token.
type CheckResultWriter struct {
	client client.Client
}

// NewCheckResultWriter returns a CheckResultWriter for the GitHub API at
// baseURL, on CI's token.
func NewCheckResultWriter(baseURL string) CheckResultWriter {
	return CheckResultWriter{client: client.New(baseURL)}
}

// WriteCheckResult writes result on repository as a finished check run.
func (w CheckResultWriter) WriteCheckResult(
	ctx context.Context, repository string, result forge.CheckResult,
) error {
	conclusion := "failure"
	if result.Passed {
		conclusion = "success"
	}
	err := w.client.CreateCheckRun(ctx, repository, client.GitHubCheckRun{
		Name: result.Name, HeadSHA: result.HeadSHA,
		Status: "completed", Conclusion: conclusion,
		Output: client.GitHubOutput{
			Title: result.Title, Summary: result.Summary,
		},
	})
	if errors.Is(err, client.ErrRepository) {
		return repositoryError{err: err}
	}
	return err
}

// repositoryError preserves client.ErrRepository's wording and unwrap chain
// while also matching forge.ErrRepository.
type repositoryError struct {
	err error
}

func (e repositoryError) Error() string {
	return e.err.Error()
}

func (e repositoryError) Unwrap() []error {
	return []error{e.err, forge.ErrRepository}
}
