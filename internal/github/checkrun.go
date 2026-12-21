package github

import (
	"context"
	"encoding/json"
	"fmt"
)

// CheckRun is a check result on one commit, with the fields that GitHub's
// API names. Only GitHub Apps can create check runs, so a person's token
// cannot. But any App allowed to write checks can, GitHub Actions' own
// token included: what keeps a check run from being faked is the ruleset,
// which requires the check from the zhongkui App.
type CheckRun struct {
	// Name names the check. A ruleset can require a check by its name.
	Name string `json:"name"`
	// HeadSHA is the commit's full SHA.
	HeadSHA string `json:"head_sha"`
	// Status is completed when the check has finished.
	Status string `json:"status"`
	// Conclusion is how a completed check ended, such as success or
	// failure.
	Conclusion string `json:"conclusion"`
	Output     Output `json:"output"`
}

// Output is what a check run shows: a title of one line, and a summary in
// Markdown.
type Output struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
}

// CreateCheckRun creates run in repo, owner/name on GitHub.
func (c Client) CreateCheckRun(
	ctx context.Context, repo string, run CheckRun,
) error {
	token, err := envToken()
	if err != nil {
		return err
	}
	// A struct of strings always encodes.
	body, _ := json.Marshal(run)
	err = c.post(ctx, token, "/repos/"+repo+"/check-runs", body)
	if err != nil {
		return fmt.Errorf("creating the check run: %w", err)
	}
	return nil
}
