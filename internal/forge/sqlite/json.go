package sqlite

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
)

const formatVersion = 1

type pullRequestJSON struct {
	V                 int                    `json:"v"`
	RemoteID          string                 `json:"remoteId,omitempty"`
	Repository        string                 `json:"repository"`
	Number            int                    `json:"number"`
	Title             string                 `json:"title,omitempty"`
	URL               string                 `json:"url,omitempty"`
	Body              string                 `json:"body,omitempty"`
	State             forge.PullRequestState `json:"state,omitempty"`
	Draft             bool                   `json:"draft,omitempty"`
	Author            string                 `json:"author,omitempty"`
	Head              string                 `json:"head,omitempty"`
	Additions         int                    `json:"additions,omitempty"`
	Deletions         int                    `json:"deletions,omitempty"`
	ChangedFiles      int                    `json:"changedFiles,omitempty"`
	CreatedAt         time.Time              `json:"createdAt,omitzero"`
	UpdatedAt         time.Time              `json:"updatedAt,omitzero"`
	Origin            forge.Origin           `json:"origin,omitempty"`
	Mergeable         forge.Mergeable        `json:"mergeable,omitempty"`
	Closure           *closureJSON           `json:"closure,omitempty"`
	CutShort          []forge.List           `json:"cutShort,omitempty"`
	Comments          []commentJSON          `json:"comments,omitempty"`
	Reviews           []reviewJSON           `json:"reviews,omitempty"`
	Commits           []commitJSON           `json:"commits,omitempty"`
	MergeCommitChecks []checkJSON            `json:"mergeCommitChecks,omitempty"`
}

type closureJSON struct {
	Who string    `json:"who,omitempty"`
	At  time.Time `json:"at,omitzero"`
	URL string    `json:"url,omitempty"`
}

type commentJSON struct {
	ID        string    `json:"id,omitempty"`
	Author    string    `json:"author,omitempty"`
	Body      string    `json:"body,omitempty"`
	Path      string    `json:"path,omitempty"`
	Line      *int      `json:"line,omitempty"`
	URL       string    `json:"url,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

type reviewJSON struct {
	ID          string            `json:"id,omitempty"`
	Author      string            `json:"author,omitempty"`
	State       forge.ReviewState `json:"state,omitempty"`
	StateText   string            `json:"stateText,omitempty"`
	Body        string            `json:"body,omitempty"`
	URL         string            `json:"url,omitempty"`
	SubmittedAt time.Time         `json:"submittedAt,omitzero"`
	Commit      string            `json:"commit,omitempty"`
	Ours        bool              `json:"ours,omitempty"`
	Comments    []commentJSON     `json:"comments,omitempty"`
}

type commitJSON struct {
	SHA         string      `json:"sha,omitempty"`
	URL         string      `json:"url,omitempty"`
	Headline    string      `json:"headline,omitempty"`
	CommittedAt time.Time   `json:"committedAt,omitzero"`
	AuthorLogin string      `json:"authorLogin,omitempty"`
	AuthorName  string      `json:"authorName,omitempty"`
	Checks      []checkJSON `json:"checks,omitempty"`
}

type checkJSON struct {
	ID          string              `json:"id,omitempty"`
	Name        string              `json:"name,omitempty"`
	Kind        forge.CheckKind     `json:"kind,omitempty"`
	Attempt     forge.AttemptResult `json:"attempt,omitempty"`
	ResultText  string              `json:"resultText,omitempty"`
	Who         string              `json:"who,omitempty"`
	SourceID    int64               `json:"sourceId,omitempty"`
	RunID       int64               `json:"runId,omitempty"`
	StartedAt   time.Time           `json:"startedAt,omitzero"`
	CompletedAt time.Time           `json:"completedAt,omitzero"`
	CreatedAt   time.Time           `json:"createdAt,omitzero"`
	URL         string              `json:"url,omitempty"`
}

func encodePullRequest(p forge.PullRequest) pullRequestJSON {
	dto := pullRequestJSON{
		V: formatVersion, RemoteID: p.RemoteID, Repository: p.Repository,
		Number: p.Number, Title: p.Title, URL: p.URL, Body: p.Body,
		State: p.State, Draft: p.Draft, Author: p.Author, Head: p.Head,
		Additions: p.Additions, Deletions: p.Deletions,
		ChangedFiles: p.ChangedFiles, CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt, Origin: p.Origin, Mergeable: p.Mergeable,
		CutShort: p.CutShort, Comments: convertSlice(p.Comments, func(c forge.Comment) commentJSON {
			return commentJSON(c)
		}),
		Reviews:           encodeReviews(p.Reviews),
		Commits:           encodeCommits(p.Commits),
		MergeCommitChecks: convertSlice(p.MergeCommitChecks, encodeCheck),
	}
	if p.Closure != nil {
		cl := closureJSON(*p.Closure)
		dto.Closure = &cl
	}
	return dto
}

func encodeReviews(in []forge.Review) []reviewJSON {
	return convertSlice(in, func(r forge.Review) reviewJSON {
		return reviewJSON{
			ID: r.ID, Author: r.Author, State: r.State, Body: r.Body,
			URL: r.URL, SubmittedAt: r.SubmittedAt, Commit: r.Commit,
			Ours: r.Ours,
			Comments: convertSlice(r.Comments, func(c forge.Comment) commentJSON {
				return commentJSON(c)
			}),
		}
	})
}

func encodeCommits(in []forge.Commit) []commitJSON {
	return convertSlice(in, func(c forge.Commit) commitJSON {
		return commitJSON{
			SHA: c.SHA, URL: c.URL, Headline: c.Headline,
			CommittedAt: c.CommittedAt, AuthorLogin: c.AuthorLogin,
			AuthorName: c.AuthorName,
			Checks:     convertSlice(c.Checks, encodeCheck),
		}
	})
}

func encodeCheck(c forge.Check) checkJSON {
	return checkJSON{
		ID: c.ID, Name: c.Name, Kind: c.Kind, Attempt: c.Attempt, Who: c.Who,
		SourceID: c.SourceID, RunID: c.RunID, StartedAt: c.StartedAt,
		CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt, URL: c.URL,
	}
}

func decodeCheck(k checkJSON) forge.Check {
	attempt := k.Attempt
	switch {
	case attempt == "other":
		attempt = normalizeLegacyAttempt(k.ResultText)
	case attempt == forge.AttemptPassed && k.ResultText != "":
		if norm := normalizeLegacyAttempt(k.ResultText); norm == forge.AttemptSkipped ||
			norm == forge.AttemptNeutral {
			attempt = norm
		}
	}
	return forge.Check{
		ID: k.ID, Name: k.Name, Kind: k.Kind, Attempt: attempt, Who: k.Who,
		SourceID: k.SourceID, RunID: k.RunID, StartedAt: k.StartedAt,
		CompletedAt: k.CompletedAt, CreatedAt: k.CreatedAt, URL: k.URL,
	}
}

func normalizeLegacyAttempt(raw string) forge.AttemptResult {
	norm := forge.AttemptResult(
		strings.ReplaceAll(strings.ToLower(raw), "_", " "),
	)
	switch norm {
	case forge.AttemptPending, forge.AttemptPassed, forge.AttemptSkipped,
		forge.AttemptNeutral, forge.AttemptFailed,
		forge.AttemptCancelled, forge.AttemptTimedOut,
		forge.AttemptActionRequired, forge.AttemptStale,
		forge.AttemptStartupFailure, forge.AttemptError, forge.AttemptUnclear:
		return norm
	default:
		return forge.AttemptUnclear
	}
}

func decodeReview(r reviewJSON) forge.Review {
	state := r.State
	if state == "" && r.StateText != "" {
		state = normalizeLegacyReviewState(r.StateText)
	}
	return forge.Review{
		ID: r.ID, Author: r.Author, State: state, Body: r.Body,
		URL: r.URL, SubmittedAt: r.SubmittedAt, Commit: r.Commit, Ours: r.Ours,
		Comments: convertSlice(r.Comments, func(c commentJSON) forge.Comment {
			return forge.Comment(c)
		}),
	}
}

func normalizeLegacyReviewState(raw string) forge.ReviewState {
	norm := forge.ReviewState(
		strings.ReplaceAll(strings.ToLower(raw), "_", " "),
	)
	switch norm {
	case forge.ReviewApproved, forge.ReviewChangesRequested,
		forge.ReviewCommented, forge.ReviewDismissed:
		return norm
	default:
		return forge.ReviewUnknown
	}
}

func decodePullRequest(row pullRequestRow) (forge.PullRequest, error) {
	fail := func(err error) (forge.PullRequest, error) {
		return forge.PullRequest{}, fmt.Errorf(
			"stored pull request %s#%d: %w", row.Repository, row.Number, err,
		)
	}
	var dto pullRequestJSON
	if err := json.Unmarshal([]byte(row.PullRequest), &dto); err != nil {
		return fail(err)
	}
	if dto.V != formatVersion {
		return fail(fmt.Errorf("unsupported format %d", dto.V))
	}
	pr := forge.PullRequest{
		RemoteID: dto.RemoteID, Repository: dto.Repository, Number: dto.Number,
		Title: dto.Title, URL: dto.URL, Body: dto.Body, State: dto.State,
		Draft: dto.Draft, Author: dto.Author, Head: dto.Head,
		Additions: dto.Additions, Deletions: dto.Deletions,
		ChangedFiles: dto.ChangedFiles, CreatedAt: dto.CreatedAt,
		UpdatedAt: dto.UpdatedAt, Origin: dto.Origin, Mergeable: dto.Mergeable,
		CutShort: dto.CutShort,
		Comments: convertSlice(dto.Comments, func(c commentJSON) forge.Comment {
			return forge.Comment(c)
		}),
		Reviews: convertSlice(dto.Reviews, decodeReview),
		Commits: convertSlice(dto.Commits, func(c commitJSON) forge.Commit {
			return forge.Commit{
				SHA: c.SHA, URL: c.URL, Headline: c.Headline,
				CommittedAt: c.CommittedAt, AuthorLogin: c.AuthorLogin,
				AuthorName: c.AuthorName,
				Checks:     convertSlice(c.Checks, decodeCheck),
			}
		}),
		MergeCommitChecks: convertSlice(dto.MergeCommitChecks, decodeCheck),
	}
	if dto.Closure != nil {
		cl := forge.Closure(*dto.Closure)
		pr.Closure = &cl
	}
	if err := pr.Validate(); err != nil {
		return fail(err)
	}
	return pr, nil
}

func convertSlice[A, B any](in []A, fn func(A) B) []B {
	if len(in) == 0 {
		return nil
	}
	out := make([]B, len(in))
	for i, v := range in {
		out[i] = fn(v)
	}
	return out
}
