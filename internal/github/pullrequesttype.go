package github

import (
	"strconv"
	"strings"
	"time"
)

// SettingsStatus says what GitHub returned for .zhongkui/config.toml on main.
type SettingsStatus string

const (
	// SettingsUnknown means GitHub did not supply main or its settings entry.
	SettingsUnknown SettingsStatus = ""
	// SettingsMissing means main confirmed .zhongkui/config.toml is absent.
	SettingsMissing SettingsStatus = "missing"
	// SettingsPresent means .zhongkui/config.toml came back as readable text.
	SettingsPresent SettingsStatus = "present"
	// SettingsUnreadable means the entry exists on main but is not a readable
	// text blob (for example, a directory, binary or truncated blob).
	SettingsUnreadable SettingsStatus = "unreadable"
)

// RulesStatus says whether main's required checks were read completely.
type RulesStatus string

const (
	// RulesUnknown means rules were absent, malformed or could not be read
	// completely, including unreadable classic branch protection.
	RulesUnknown RulesStatus = ""
	// RulesKnown means all active ref rules and classic branch protection were
	// read completely.
	RulesKnown RulesStatus = "known"
	// RulesTruncated means main had more than 100 active ref rules.
	RulesTruncated RulesStatus = "truncated"
)

// RequiredCheck is one status check required on main. AppID is the GitHub App
// database ID when required from a specific app, or 0 when any source counts.
type RequiredCheck struct {
	Name  string `json:"name"`
	AppID int64  `json:"appId,omitempty"`
}

// RepositoryMain holds main's pinned commit, settings blob and required checks
// read on a GitHub look.
type RepositoryMain struct {
	// SHA is main's target commit OID, or "" when main was not returned.
	SHA            string          `json:"sha,omitempty"`
	SettingsStatus SettingsStatus  `json:"settingsStatus,omitempty"`
	SettingsBlobID string          `json:"settingsBlobId,omitempty"`
	SettingsText   string          `json:"settingsText,omitempty"`
	RulesStatus    RulesStatus     `json:"rulesStatus,omitempty"`
	RequiredChecks []RequiredCheck `json:"requiredChecks,omitempty"`
}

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
	// IsCrossRepository is nil on legacy rows that did not read origin.
	IsCrossRepository *bool `json:"isCrossRepository,omitempty"`
}

// Key returns the name that zk knows the pull request by, owner/name#number in
// lower case: GitHub does not tell capitals apart in these names.
func (p PullRequest) Key() string {
	return strings.ToLower(p.Repository.NameWithOwner) + "#" +
		strconv.Itoa(p.Number)
}

// TruncatedLists returns the names of required lists on p that GitHub
// truncated, in a stable order.
func (p PullRequest) TruncatedLists() []string {
	var cut []string
	if head := latest(p); head != nil && head.StatusCheckRollup != nil &&
		head.StatusCheckRollup.Contexts.Truncated() {
		cut = append(cut, "checks")
	}
	if p.Reviews.Truncated() {
		cut = append(cut, "reviews")
	}
	for _, r := range p.Reviews.Nodes {
		if r.Comments.Truncated() {
			cut = append(cut, "review comments")
			break
		}
	}
	if p.Comments.Truncated() {
		cut = append(cut, "comments")
	}
	return cut
}

// ClosedEvent is a closing of a pull request, by hand or by merging it.
type ClosedEvent struct {
	Actor     Actor     `json:"actor"`
	CreatedAt time.Time `json:"createdAt"`
	URL       string    `json:"url"`
}

// PageInfo says whether a GitHub list had more entries than were returned.
type PageInfo struct {
	HasNextPage     bool `json:"hasNextPage,omitempty"`
	HasPreviousPage bool `json:"hasPreviousPage,omitempty"`
}

// List is the newest entries of a list, and how many there are in all.
type List[T any] struct {
	TotalCount int      `json:"totalCount"`
	Nodes      []T      `json:"nodes"`
	PageInfo   PageInfo `json:"pageInfo,omitzero"`
}

// Truncated reports whether GitHub had more entries than this list holds.
func (l List[T]) Truncated() bool {
	return l.PageInfo.HasNextPage || l.PageInfo.HasPreviousPage ||
		l.TotalCount > len(l.Nodes)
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

// ReviewCommit is the commit that a submitted review targeted.
type ReviewCommit struct {
	OID string `json:"oid"`
}

// Review is a review, with its comments on code.
type Review struct {
	SubmittedAt     time.Time     `json:"submittedAt"`
	State           string        `json:"state"`
	Body            string        `json:"body"`
	Author          Actor         `json:"author"`
	Comments        List[Comment] `json:"comments"`
	ID              string        `json:"id"`
	URL             string        `json:"url"`
	Commit          *ReviewCommit `json:"commit,omitempty"`
	ViewerDidAuthor bool          `json:"viewerDidAuthor,omitempty"`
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
	Permalink  string `json:"permalink"`
	TargetURL  string `json:"targetUrl"`
	Creator    Actor  `json:"creator"`
	DatabaseID int64  `json:"databaseId,omitempty"`
}
