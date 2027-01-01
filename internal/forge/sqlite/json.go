package sqlite

import (
	"encoding/json"
	"fmt"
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
	ID          string        `json:"id,omitempty"`
	Author      string        `json:"author,omitempty"`
	StateText   string        `json:"stateText,omitempty"`
	Body        string        `json:"body,omitempty"`
	URL         string        `json:"url,omitempty"`
	SubmittedAt time.Time     `json:"submittedAt,omitzero"`
	Commit      string        `json:"commit,omitempty"`
	Ours        bool          `json:"ours,omitempty"`
	CommentOnly bool          `json:"commentOnly,omitempty"`
	Comments    []commentJSON `json:"comments,omitempty"`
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
	Reported    string              `json:"reported,omitempty"`
	ResultText  string              `json:"resultText,omitempty"`
	Text        string              `json:"text,omitempty"`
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
		V: formatVersion, RemoteID: p.RemoteID(), Repository: p.Repository(),
		Number: p.Number(), Title: p.Title(), URL: p.URL(), Body: p.Body(),
		State: p.State(), Draft: p.Draft(), Author: p.Author(), Head: p.Head(),
		Additions: p.Additions(), Deletions: p.Deletions(),
		ChangedFiles: p.ChangedFiles(), CreatedAt: p.CreatedAt(),
		UpdatedAt: p.UpdatedAt(), Origin: p.Origin(), Mergeable: p.Mergeable(),
		CutShort: p.CutShort(), Comments: encodeComments(p.Comments()),
		Reviews:           encodeReviews(p.Reviews()),
		Commits:           encodeCommits(p.Commits()),
		MergeCommitChecks: encodeChecks(p.MergeCommitChecks()),
	}
	if cl := p.Closure(); cl != nil {
		dto.Closure = &closureJSON{Who: cl.Who(), At: cl.At(), URL: cl.URL()}
	}
	return dto
}

func encodeComments(in []forge.Comment) []commentJSON {
	if len(in) == 0 {
		return nil
	}
	out := make([]commentJSON, len(in))
	for i, c := range in {
		out[i] = commentJSON{
			ID: c.ID(), Author: c.Author(), Body: c.Body(), Path: c.Path(),
			Line: c.Line(), URL: c.URL(), CreatedAt: c.CreatedAt(),
		}
	}
	return out
}

func encodeReviews(in []forge.Review) []reviewJSON {
	if len(in) == 0 {
		return nil
	}
	out := make([]reviewJSON, len(in))
	for i, r := range in {
		out[i] = reviewJSON{
			ID: r.ID(), Author: r.Author(), StateText: r.StateText(),
			Body: r.Body(), URL: r.URL(), SubmittedAt: r.SubmittedAt(),
			Commit: r.Commit(), Ours: r.Ours(), CommentOnly: r.CommentOnly(),
			Comments: encodeComments(r.Comments()),
		}
	}
	return out
}

func encodeCommits(in []forge.Commit) []commitJSON {
	if len(in) == 0 {
		return nil
	}
	out := make([]commitJSON, len(in))
	for i, c := range in {
		out[i] = commitJSON{
			SHA: c.SHA(), URL: c.URL(), Headline: c.Headline(),
			CommittedAt: c.CommittedAt(), AuthorLogin: c.AuthorLogin(),
			AuthorName: c.AuthorName(), Checks: encodeChecks(c.Checks()),
		}
	}
	return out
}

func encodeChecks(in []forge.Check) []checkJSON {
	if len(in) == 0 {
		return nil
	}
	out := make([]checkJSON, len(in))
	for i, c := range in {
		out[i] = checkJSON{
			ID: c.ID(), Name: c.Name(), Kind: c.Kind(), Attempt: c.Attempt(),
			Reported: c.Reported(), ResultText: c.ResultText(), Text: c.Text(),
			Who: c.Who(), SourceID: c.SourceID(), RunID: c.RunID(),
			StartedAt: c.StartedAt(), CompletedAt: c.CompletedAt(),
			CreatedAt: c.CreatedAt(), URL: c.URL(),
		}
	}
	return out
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
	in := forge.PullRequestInput{
		RemoteID: dto.RemoteID, Repository: dto.Repository, Number: dto.Number,
		Title: dto.Title, URL: dto.URL, Body: dto.Body, State: dto.State,
		Draft: dto.Draft, Author: dto.Author, Head: dto.Head,
		Additions: dto.Additions, Deletions: dto.Deletions,
		ChangedFiles: dto.ChangedFiles, CreatedAt: dto.CreatedAt,
		UpdatedAt: dto.UpdatedAt, Origin: dto.Origin, Mergeable: dto.Mergeable,
		CutShort: dto.CutShort,
	}
	if dto.Closure != nil {
		cl := forge.NewClosure(dto.Closure.Who, dto.Closure.At, dto.Closure.URL)
		in.Closure = &cl
	}
	var err error
	if in.Comments, err = decodeComments(dto.Comments); err != nil {
		return fail(err)
	}
	if in.Reviews, err = decodeReviews(dto.Reviews); err != nil {
		return fail(err)
	}
	if in.Commits, err = decodeCommits(dto.Commits); err != nil {
		return fail(err)
	}
	if in.MergeCommitChecks, err = decodeChecks(dto.MergeCommitChecks); err != nil {
		return fail(err)
	}
	built, err := forge.NewPullRequest(in)
	if err != nil {
		return fail(err)
	}
	return built, nil
}

func decodeComments(in []commentJSON) ([]forge.Comment, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]forge.Comment, len(in))
	for i, c := range in {
		built, err := forge.NewComment(forge.CommentInput(c))
		if err != nil {
			return nil, err
		}
		out[i] = built
	}
	return out, nil
}

func decodeReviews(in []reviewJSON) ([]forge.Review, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]forge.Review, len(in))
	for i, r := range in {
		comments, err := decodeComments(r.Comments)
		if err != nil {
			return nil, err
		}
		built, err := forge.NewReview(forge.ReviewInput{
			ID: r.ID, Author: r.Author, StateText: r.StateText, Body: r.Body,
			URL: r.URL, SubmittedAt: r.SubmittedAt, Commit: r.Commit,
			Ours: r.Ours, CommentOnly: r.CommentOnly, Comments: comments,
		})
		if err != nil {
			return nil, err
		}
		out[i] = built
	}
	return out, nil
}

func decodeCommits(in []commitJSON) ([]forge.Commit, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]forge.Commit, len(in))
	for i, c := range in {
		checks, err := decodeChecks(c.Checks)
		if err != nil {
			return nil, err
		}
		built, err := forge.NewCommit(forge.CommitInput{
			SHA: c.SHA, URL: c.URL, Headline: c.Headline,
			CommittedAt: c.CommittedAt, AuthorLogin: c.AuthorLogin,
			AuthorName: c.AuthorName, Checks: checks,
		})
		if err != nil {
			return nil, err
		}
		out[i] = built
	}
	return out, nil
}

func decodeChecks(in []checkJSON) ([]forge.Check, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]forge.Check, len(in))
	for i, c := range in {
		built, err := forge.NewCheck(forge.CheckInput(c))
		if err != nil {
			return nil, err
		}
		out[i] = built
	}
	return out, nil
}
