// This file posts one comment-only review on a pull request at a chosen
// commit and reads back its ID and web link. It checks all arguments before
// fetching a login token, never approves, requests changes, or merges, and
// shares the client's token renewal, error masking, and redirect refusal.

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/spacelions/zhongkui/internal/github/internal/repository"
)

// commitSHAPattern matches a full lowercase Git commit SHA (SHA-1 or SHA-256).
var commitSHAPattern = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)

// GitHubCreatedReview is the review that GitHub created on a pull request.
type GitHubCreatedReview struct {
	ID  int64  `json:"id"`
	URL string `json:"html_url"`
}

// commentReview is the only pull request review payload that zk ever sends.
type commentReview struct {
	CommitID string `json:"commit_id"`
	Body     string `json:"body"`
	Event    string `json:"event"`
}

// CreateReview posts a comment-only review on pull request number of repo
// (owner/name) at commitID, and returns the created review's ID and URL. It
// never approves, requests changes, or merges. Inputs are validated before any
// token lookup or request.
func (c Client) CreateReview(
	ctx context.Context, repo string, number int, commitID, body string,
) (GitHubCreatedReview, error) {
	const doing = "creating the pull request review"
	if err := validateReviewInput(repo, number, commitID, body); err != nil {
		return GitHubCreatedReview{}, fmt.Errorf("%s: %w", doing, err)
	}
	path := "/pulls/" + strconv.Itoa(number) + "/reviews"
	payload := commentReview{
		CommitID: commitID,
		Body:     body,
		Event:    "COMMENT",
	}
	raw, err := c.post(ctx, repo, path, http.StatusOK, payload)
	if err != nil {
		return GitHubCreatedReview{}, fmt.Errorf("%s: %w", doing, err)
	}
	var created GitHubCreatedReview
	if err := json.Unmarshal(raw, &created); err != nil {
		return GitHubCreatedReview{}, fmt.Errorf(
			"%s: the response is not GitHub's JSON", doing,
		)
	}
	if created.ID <= 0 || strings.TrimSpace(created.URL) == "" {
		return GitHubCreatedReview{}, fmt.Errorf(
			"%s: the response has no review ID or URL", doing,
		)
	}
	return created, nil
}

// validateReviewInput checks the arguments of CreateReview before token lookup.
func validateReviewInput(
	repo string, number int, commitID, body string,
) error {
	if !repository.Valid(repo) {
		return fmt.Errorf("%q %w", repo, ErrRepository)
	}
	if number < 1 {
		return errors.New("pull request number must be positive")
	}
	if !commitSHAPattern.MatchString(commitID) {
		return errors.New("commit ID is not a full commit SHA")
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("review body is empty")
	}
	return nil
}
