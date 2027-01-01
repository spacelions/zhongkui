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
	"fmt"
	"slices"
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

// PullRequestInput holds the fields used to construct a validated PullRequest.
type PullRequestInput struct {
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

// PullRequest is an immutable validated pull request in zk's words. Its zero
// value is safe to inspect and reports IsZero() == true.
type PullRequest struct {
	data PullRequestInput
}

// NewPullRequest validates in and returns an immutable PullRequest with all
// slices and pointers cloned. Empty State ("") is accepted so unknown future
// remote states do not fail an entire poll.
func NewPullRequest(in PullRequestInput) (PullRequest, error) {
	if err := validatePullRequest(in); err != nil {
		return PullRequest{}, err
	}
	in.Closure = cloneClosure(in.Closure)
	in.CutShort = slices.Clone(in.CutShort)
	in.Comments = cloneComments(in.Comments)
	in.Reviews = cloneReviews(in.Reviews)
	in.Commits = cloneCommits(in.Commits)
	in.MergeCommitChecks = cloneChecks(in.MergeCommitChecks)
	in.RequiredChecks = slices.Clone(in.RequiredChecks)
	return PullRequest{data: in}, nil
}

func validatePullRequest(in PullRequestInput) error {
	states := []PullRequestState{"", PullRequestOpen, PullRequestMerged, PullRequestClosed, PullRequestGone}
	switch {
	case strings.TrimSpace(in.Repository) == "":
		return fmt.Errorf("%w: repository is empty", ErrPullRequest)
	case strings.ContainsRune(in.Repository, 0):
		return fmt.Errorf("%w: repository contains NUL byte", ErrPullRequest)
	case in.Number < 1:
		return fmt.Errorf("%w: pull request number %d must be positive", ErrPullRequest, in.Number)
	case !slices.Contains(states, in.State):
		return fmt.Errorf("%w: unknown state %q", ErrPullRequest, in.State)
	case in.Origin != OriginUnknown && in.Origin != OriginSame && in.Origin != OriginFork:
		return fmt.Errorf("%w: unknown origin %q", ErrPullRequest, in.Origin)
	case in.Mergeable != MergeableUnknown && in.Mergeable != MergeableClean && in.Mergeable != MergeableConflicting:
		return fmt.Errorf("%w: unknown mergeable %q", ErrPullRequest, in.Mergeable)
	}
	for _, list := range in.CutShort {
		if !slices.Contains([]List{ListChecks, ListReviews, ListReviewComments, ListComments}, list) {
			return fmt.Errorf("%w: unknown list %q", ErrPullRequest, list)
		}
	}
	return nil
}

// RemoteID returns the remote service's opaque ID for p.
func (p PullRequest) RemoteID() string { return p.data.RemoteID }

// Repository returns p's repository name.
func (p PullRequest) Repository() string { return p.data.Repository }

// Number returns p's pull request number.
func (p PullRequest) Number() int { return p.data.Number }

// Title returns p's title.
func (p PullRequest) Title() string { return p.data.Title }

// URL returns p's link.
func (p PullRequest) URL() string { return p.data.URL }

// Body returns p's description body.
func (p PullRequest) Body() string { return p.data.Body }

// State returns p's state.
func (p PullRequest) State() PullRequestState { return p.data.State }

// Draft reports whether p is a draft.
func (p PullRequest) Draft() bool { return p.data.Draft }

// Author returns p's author login, or "" if deleted.
func (p PullRequest) Author() string { return p.data.Author }

// Head returns the head commit SHA.
func (p PullRequest) Head() string { return p.data.Head }

// Additions returns the number of added lines.
func (p PullRequest) Additions() int { return p.data.Additions }

// Deletions returns the number of deleted lines.
func (p PullRequest) Deletions() int { return p.data.Deletions }

// ChangedFiles returns the number of changed files.
func (p PullRequest) ChangedFiles() int { return p.data.ChangedFiles }

// CreatedAt returns when p was opened.
func (p PullRequest) CreatedAt() time.Time { return p.data.CreatedAt }

// UpdatedAt returns when p was last updated.
func (p PullRequest) UpdatedAt() time.Time { return p.data.UpdatedAt }

// Origin returns whether p comes from a fork or the same repository.
func (p PullRequest) Origin() Origin { return p.data.Origin }

// Mergeable returns whether p can be merged cleanly.
func (p PullRequest) Mergeable() Mergeable { return p.data.Mergeable }

// Closure returns a copy of p's closing event, or nil.
func (p PullRequest) Closure() *Closure { return cloneClosure(p.data.Closure) }

// CutShort returns a copy of the lists that the remote service cut short.
func (p PullRequest) CutShort() []List { return slices.Clone(p.data.CutShort) }

// Comments returns a copy of p's top-level comments.
func (p PullRequest) Comments() []Comment { return cloneComments(p.data.Comments) }

// Reviews returns a copy of p's submitted reviews.
func (p PullRequest) Reviews() []Review { return cloneReviews(p.data.Reviews) }

// Commits returns a copy of p's commits.
func (p PullRequest) Commits() []Commit { return cloneCommits(p.data.Commits) }

// MergeCommitChecks returns a copy of the merge commit's checks.
func (p PullRequest) MergeCommitChecks() []Check { return cloneChecks(p.data.MergeCommitChecks) }

// RequiredChecks returns a copy of the required check outcomes.
func (p PullRequest) RequiredChecks() []RequiredCheckOutcome {
	return slices.Clone(p.data.RequiredChecks)
}

// IsZero reports whether p is the zero value.
func (p PullRequest) IsZero() bool {
	return p.data.Repository == "" && p.data.Number == 0
}

// Key returns the canonical lower-case key for p, repository#number.
func (p PullRequest) Key() string {
	return PullRequestKey(p.data.Repository, p.data.Number)
}

// ClosedReason returns "", "merged", "closed", or "gone".
func (p PullRequest) ClosedReason() string {
	switch p.data.State {
	case PullRequestMerged:
		return "merged"
	case PullRequestClosed:
		return "closed"
	case PullRequestGone:
		return "gone"
	default:
		return ""
	}
}

// WithRequiredChecks returns a copy of p with RequiredChecks replaced by a
// clone of checks.
func (p PullRequest) WithRequiredChecks(
	checks []RequiredCheckOutcome,
) PullRequest {
	next := p.data
	next.RequiredChecks = slices.Clone(checks)
	return PullRequest{data: next}
}

// AsGone returns a copy of p marked PullRequestGone.
func (p PullRequest) AsGone() PullRequest {
	next := p.data
	next.State = PullRequestGone
	return PullRequest{data: next}
}
