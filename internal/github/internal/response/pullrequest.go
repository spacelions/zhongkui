// Package response holds GitHub's own structs for a pull request, as GitHub
// returns them. Their JSON field names are GitHub's, and they have no
// methods: zk's readings of them are in pullrequest.
package response

import "time"

// GitHubPullRequest is a pull request as GitHub returns it. Its JSON form has
// the field names of GitHub's response.
type GitHubPullRequest struct {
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
	HeadRefOID       string           `json:"headRefOid"`
	Additions        int              `json:"additions"`
	Deletions        int              `json:"deletions"`
	ChangedFiles     int              `json:"changedFiles"`
	Mergeable        string           `json:"mergeable"`
	MergeStateStatus string           `json:"mergeStateStatus"`
	ReviewDecision   string           `json:"reviewDecision"`
	Repository       GitHubRepository `json:"repository"`
	// Author is zero when the account was deleted.
	Author   GitHubActor                  `json:"author"`
	Comments GitHubList[GitHubComment]    `json:"comments"`
	Reviews  GitHubList[GitHubReview]     `json:"reviews"`
	Commits  GitHubList[GitHubHeadCommit] `json:"commits"`
	// MergeCommit is nil for a pull request that has not been merged.
	MergeCommit *GitHubCommit `json:"mergeCommit"`
	CreatedAt   time.Time     `json:"createdAt"`
	// TimelineItems holds the last time that it was closed or merged.
	TimelineItems GitHubList[GitHubClosedEvent] `json:"timelineItems"`
	// IsCrossRepository is nil on legacy rows that did not read origin.
	IsCrossRepository *bool `json:"isCrossRepository,omitempty"`
}

// GitHubClosedEvent is a closing of a pull request, by hand or by merging it.
type GitHubClosedEvent struct {
	Actor     GitHubActor `json:"actor"`
	CreatedAt time.Time   `json:"createdAt"`
	URL       string      `json:"url"`
}

// GitHubPageInfo says whether a GitHub list had more entries than were
// returned.
type GitHubPageInfo struct {
	HasNextPage     bool `json:"hasNextPage,omitempty"`
	HasPreviousPage bool `json:"hasPreviousPage,omitempty"`
}

// GitHubList is the newest entries of a list, and how many there are in all.
type GitHubList[T any] struct {
	TotalCount int            `json:"totalCount"`
	Nodes      []T            `json:"nodes"`
	PageInfo   GitHubPageInfo `json:"pageInfo,omitzero"`
}

// GitHubActor is whoever wrote something.
type GitHubActor struct {
	Login string `json:"login"`
}

// GitHubRepository is a pull request's repository, with what decides who may
// merge past its rules.
type GitHubRepository struct {
	NameWithOwner    string                    `json:"nameWithOwner"`
	ViewerPermission string                    `json:"viewerPermission"`
	Rulesets         GitHubList[GitHubRuleset] `json:"rulesets"`
}

// GitHubRuleset is a set of rules of a repository.
type GitHubRuleset struct {
	Target       string `json:"target"`
	Enforcement  string `json:"enforcement"`
	BypassActors struct {
		// Nodes is zero where GitHub does not tell the viewer who it is.
		Nodes []struct {
			RepositoryRoleName string `json:"repositoryRoleName"`
		} `json:"nodes"`
	} `json:"bypassActors"`
}

// GitHubComment is a comment on a pull request, or on a line of its code.
// Path and Line are a comment on code's own; Line is nil once the code has
// changed.
type GitHubComment struct {
	CreatedAt time.Time   `json:"createdAt"`
	Path      string      `json:"path"`
	Line      *int        `json:"line"`
	Body      string      `json:"body"`
	Author    GitHubActor `json:"author"`
	ID        string      `json:"id"`
	URL       string      `json:"url"`
}

// GitHubReviewCommit is the commit that a submitted review targeted.
type GitHubReviewCommit struct {
	OID string `json:"oid"`
}

// GitHubReview is a review, with its comments on code.
type GitHubReview struct {
	SubmittedAt     time.Time                 `json:"submittedAt"`
	State           string                    `json:"state"`
	Body            string                    `json:"body"`
	Author          GitHubActor               `json:"author"`
	Comments        GitHubList[GitHubComment] `json:"comments"`
	ID              string                    `json:"id"`
	URL             string                    `json:"url"`
	Commit          *GitHubReviewCommit       `json:"commit,omitempty"`
	ViewerDidAuthor bool                      `json:"viewerDidAuthor,omitempty"`
}

// GitHubHeadCommit is the latest commit, with its checks.
type GitHubHeadCommit struct {
	Commit GitHubCommit `json:"commit"`
}

// GitHubCommit is a commit, with its checks. zk asks the rest of the latest
// commit only, not of a merge commit.
type GitHubCommit struct {
	StatusCheckRollup *struct {
		Contexts GitHubList[GitHubCheck] `json:"contexts"`
	} `json:"statusCheckRollup"`
	OID             string    `json:"oid"`
	URL             string    `json:"url"`
	MessageHeadline string    `json:"messageHeadline"`
	CommittedDate   time.Time `json:"committedDate"`
	// Author is who wrote it, with the account when GitHub knows one.
	Author struct {
		Name string      `json:"name"`
		User GitHubActor `json:"user"`
	} `json:"author"`
}

// GitHubCheck is a check run or a commit status. A check run has a Name, a
// Status, a Conclusion once it has completed, and the times it started and
// completed; a commit status has a Context, a State and the time it was made.
type GitHubCheck struct {
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"startedAt"`
	CompletedAt time.Time `json:"completedAt"`
	CheckSuite  struct {
		App struct {
			Slug       string `json:"slug"`
			DatabaseID int64  `json:"databaseId,omitempty"`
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
	Permalink  string      `json:"permalink"`
	TargetURL  string      `json:"targetUrl"`
	Creator    GitHubActor `json:"creator"`
	DatabaseID int64       `json:"databaseId,omitempty"`
}
