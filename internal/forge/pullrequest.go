// Package forge defines zk's vendor-neutral domain types for where code is
// discussed: pull requests, discussions, commits, checks, main branches, and
// polling inputs. It imports only the standard library and names no vendor.
//
// Entity identity: a pull request is identified by PullRequestKey(repository,
// number) — its repository name compared without regard to case, plus its
// positive number — while preserving the repository's display spelling.
//
// Persistence guarantees kept by internal/forge/sqlite (proved against the
// real table schema in internal/forge/sqlite/sqlite_test.go):
//
//   - pull_requests stores at most one row per (repository, number), matching
//     repository without regard to case (explicit COLLATE NOCASE in SQL);
//   - re-saving a pull request replaces its row atomically, skipping writes
//     whose closed reason and encoded payload are unchanged;
//   - forge_polls stores the latest remote change-detection marks and known
//     main-branch metadata whole, and KeepPoll writes pull requests, changes,
//     and forge_polls atomically in one transaction;
//   - corrupt stored rows fail closed and name the failing pull request or
//     forge_polls row.
package forge

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// ErrRepository is wrapped by errors for a missing or invalid repository name.
var ErrRepository = errors.New("invalid repository")

// ErrPullRequest is wrapped by errors for invalid pull request data.
var ErrPullRequest = errors.New("invalid pull request")

// PullRequestKey returns the canonical lower-case key for a pull request,
// repository#number, because repositories are matched without regard to case.
func PullRequestKey(repository string, number int) string {
	return strings.ToLower(repository) + "#" + strconv.Itoa(number)
}

// PullRequestState is whether a pull request is open, merged, closed, or gone.
type PullRequestState string

// The states of a pull request.
const (
	PullRequestOpen   PullRequestState = "open"
	PullRequestMerged PullRequestState = "merged"
	PullRequestClosed PullRequestState = "closed"
	// PullRequestGone is a pull request the remote service no longer returns.
	PullRequestGone PullRequestState = "gone"
)

// List names a pull request list that the remote service can cut short.
type List string

// The lists that can be cut short.
const (
	ListChecks         List = "checks"
	ListReviews        List = "reviews"
	ListReviewComments List = "review comments"
	ListComments       List = "comments"
)

// Origin is whether a pull request comes from another repository.
type Origin string

// The origins of a pull request; unknown when not recorded.
const (
	OriginUnknown Origin = ""
	OriginSame    Origin = "same"
	OriginFork    Origin = "fork"
)

// Mergeable says whether an open pull request can be merged cleanly.
type Mergeable string

// The mergeability states of a pull request.
const (
	MergeableUnknown     Mergeable = ""
	MergeableClean       Mergeable = "clean"
	MergeableConflicting Mergeable = "conflicting"
)

// PullRequest is a pull request as the remote service last returned it, in
// zk's words.
type PullRequest struct {
	RemoteID          string
	Repository        string
	Number            int
	Title             string
	URL               string
	Body              string
	State             PullRequestState
	Draft             bool
	Author            string
	Head              string
	Additions         int
	Deletions         int
	ChangedFiles      int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Origin            Origin
	Mergeable         Mergeable
	Closure           *Closure
	CutShort          []List
	Comments          []Comment
	Reviews           []Review
	Commits           []Commit
	MergeCommitChecks []Check
	RequiredChecks    []RequiredCheckOutcome
}

// Key returns the canonical lower-case key for p, repository#number.
func (p PullRequest) Key() string {
	return PullRequestKey(p.Repository, p.Number)
}
