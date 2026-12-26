package github

import (
	"strconv"
	"strings"
	"time"
)

// PullRequest is a pull request as GitHub answers it. Its JSON form has the
// field names of that answer.
type PullRequest struct {
	// ID is GitHub's own ID, and Number the one that people use.
	ID        string    `json:"id"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	IsDraft   bool      `json:"isDraft"`
	UpdatedAt time.Time `json:"updatedAt"`
	// HeadRefOID is the SHA of the latest commit.
	HeadRefOID       string     `json:"headRefOid"`
	Additions        int        `json:"additions"`
	Deletions        int        `json:"deletions"`
	ChangedFiles     int        `json:"changedFiles"`
	Mergeable        string     `json:"mergeable"`
	MergeStateStatus string     `json:"mergeStateStatus"`
	ReviewDecision   string     `json:"reviewDecision"`
	Repository       Repository `json:"repository"`
	// Author is zero when the account was deleted.
	Author   Actor            `json:"author"`
	Comments List[Comment]    `json:"comments"`
	Reviews  List[Review]     `json:"reviews"`
	Commits  List[headCommit] `json:"commits"`
	// MergeCommit is nil for a pull request that has not been merged.
	MergeCommit *Commit   `json:"mergeCommit"`
	CreatedAt   time.Time `json:"createdAt"`
	// TimelineItems holds the last time that it was closed or merged.
	TimelineItems List[ClosedEvent] `json:"timelineItems"`
}

// Key returns the name that zk knows the pull request by, owner/name#number in
// lower case: GitHub does not tell capitals apart in these names.
func (p PullRequest) Key() string {
	return strings.ToLower(p.Repository.NameWithOwner) + "#" +
		strconv.Itoa(p.Number)
}

// ClosedEvent is a closing of a pull request, by hand or by merging it.
type ClosedEvent struct {
	Actor     Actor     `json:"actor"`
	CreatedAt time.Time `json:"createdAt"`
	URL       string    `json:"url"`
}

// List is the newest entries of a list, and how many there are in all.
type List[T any] struct {
	TotalCount int `json:"totalCount"`
	Nodes      []T `json:"nodes"`
}

// Actor is whoever wrote something.
type Actor struct {
	Login string `json:"login"`
}

// Repository is a pull request's repository, with what decides who may merge
// past its rules.
type Repository struct {
	NameWithOwner    string        `json:"nameWithOwner"`
	ViewerPermission string        `json:"viewerPermission"`
	Rulesets         List[Ruleset] `json:"rulesets"`
}

// Ruleset is a set of rules of a repository.
type Ruleset struct {
	Target       string `json:"target"`
	Enforcement  string `json:"enforcement"`
	BypassActors struct {
		// Nodes is zero where GitHub does not tell the viewer who it is.
		Nodes []struct {
			RepositoryRoleName string `json:"repositoryRoleName"`
		} `json:"nodes"`
	} `json:"bypassActors"`
}

// Comment is a comment on a pull request, or on a line of its code. Path and
// Line are a comment on code's own; Line is nil once the code has changed.
type Comment struct {
	CreatedAt time.Time `json:"createdAt"`
	Path      string    `json:"path"`
	Line      *int      `json:"line"`
	Body      string    `json:"body"`
	Author    Actor     `json:"author"`
	ID        string    `json:"id"`
	URL       string    `json:"url"`
}

// Review is a review, with its comments on code.
type Review struct {
	SubmittedAt time.Time     `json:"submittedAt"`
	State       string        `json:"state"`
	Body        string        `json:"body"`
	Author      Actor         `json:"author"`
	Comments    List[Comment] `json:"comments"`
	ID          string        `json:"id"`
	URL         string        `json:"url"`
}

// headCommit is the latest commit, with its checks.
type headCommit struct {
	Commit Commit `json:"commit"`
}

// Commit is a commit, with its checks. zk asks the rest of the latest commit
// only, not of a merge commit.
type Commit struct {
	StatusCheckRollup *struct {
		Contexts List[Check] `json:"contexts"`
	} `json:"statusCheckRollup"`
	OID             string    `json:"oid"`
	URL             string    `json:"url"`
	MessageHeadline string    `json:"messageHeadline"`
	CommittedDate   time.Time `json:"committedDate"`
	// Author is who wrote it, with the account when GitHub knows one.
	Author struct {
		Name string `json:"name"`
		User Actor  `json:"user"`
	} `json:"author"`
}

// Check is a check run or a commit status. A check run has a Name, a Status,
// a Conclusion once it has completed, and the times it started and completed;
// a commit status has a Context, a State and the time it was made.
type Check struct {
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"startedAt"`
	CompletedAt time.Time `json:"completedAt"`
	CheckSuite  struct {
		App struct {
			Slug string `json:"slug"`
		} `json:"app"`
		// WorkflowRun is zero for a check that is not from GitHub Actions.
		WorkflowRun struct {
			Event    string `json:"event"`
			Workflow struct {
				Name string `json:"name"`
			} `json:"workflow"`
		} `json:"workflowRun"`
	} `json:"checkSuite"`
	Context   string    `json:"context"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	ID        string    `json:"id"`
	// Permalink is a check run's page, and TargetURL what a commit status
	// links, which may be none.
	Permalink string `json:"permalink"`
	TargetURL string `json:"targetUrl"`
	// Creator is who made a commit status.
	Creator Actor `json:"creator"`
}
