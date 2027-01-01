// Package forge defines zk's vendor-neutral domain types for where code is
// discussed: pull requests, discussions, commits, checks, main branches, and
// polling inputs. It imports only the standard library and names no vendor.
//
// Entity identity: a pull request is identified by PullRequestKey(repository,
// number) — its repository name compared without regard to case, plus its
// positive number — while preserving the repository's display spelling.
//
// Persistence guarantees kept by the SQLite adapter (proved against the real
// table schema by its tests):
//
//   - each pull request is stored at most once per repository and number,
//     matching repository names without regard to letter case;
//   - saving a pull request replaces its stored copy, leaving unchanged rows
//     untouched;
//   - the latest remote change-detection marks and known main-branch metadata
//     are replaced whole, and pull requests, changes, and poll metadata are
//     kept atomically in one transaction;
//   - reading a damaged or unknown stored record fails closed and names the
//     failing pull request or poll row.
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

// IsZero reports whether p is the zero value.
func (p PullRequest) IsZero() bool {
	return p.textZero() && p.stateZero() && p.listsEmpty()
}

func (p PullRequest) textZero() bool {
	return p.RemoteID == "" && p.Repository == "" && p.Number == 0 &&
		p.Title == "" && p.URL == "" && p.Body == "" && p.Author == "" &&
		p.Head == ""
}

func (p PullRequest) stateZero() bool {
	return p.State == "" && !p.Draft && p.Additions == 0 &&
		p.Deletions == 0 && p.ChangedFiles == 0 && p.CreatedAt.IsZero() &&
		p.UpdatedAt.IsZero() && p.Origin == "" && p.Mergeable == "" &&
		p.Closure == nil
}

func (p PullRequest) listsEmpty() bool {
	return len(p.CutShort) == 0 && len(p.Comments) == 0 &&
		len(p.Reviews) == 0 && len(p.Commits) == 0 &&
		len(p.MergeCommitChecks) == 0 && len(p.RequiredChecks) == 0
}

// ClosedReason returns "" for open or unknown-state pull requests, or the
// state word otherwise.
func (p PullRequest) ClosedReason() string {
	if p.State == "" || p.State == PullRequestOpen {
		return ""
	}
	return string(p.State)
}

// AsGone returns a copy of p marked as PullRequestGone.
func (p PullRequest) AsGone() PullRequest {
	p.State = PullRequestGone
	return p
}

// Validate checks p's invariants and every nested item. Empty State stays
// valid so an unknown future remote state does not fail a whole poll.
func (p PullRequest) Validate() error {
	if err := validatePullRequestHead(p); err != nil {
		return err
	}
	for _, list := range p.CutShort {
		switch list {
		case ListChecks, ListReviews, ListReviewComments, ListComments:
		default:
			return fmt.Errorf("%w: unknown cut-short list %q", ErrPullRequest, list)
		}
	}
	return validatePullRequestItems(p)
}

var (
	validStates = []PullRequestState{
		"", PullRequestOpen, PullRequestMerged, PullRequestClosed,
		PullRequestGone,
	}
	validOrigins = []Origin{OriginUnknown, OriginSame, OriginFork}
	validMerges  = []Mergeable{
		MergeableUnknown, MergeableClean, MergeableConflicting,
	}
)

func validatePullRequestHead(p PullRequest) error {
	switch {
	case strings.TrimSpace(p.Repository) == "":
		return fmt.Errorf("%w: %w: empty repository", ErrPullRequest, ErrRepository)
	case strings.ContainsRune(p.Repository, 0):
		return fmt.Errorf(
			"%w: %w: repository contains NUL byte", ErrPullRequest, ErrRepository,
		)
	case p.Number < 1:
		return fmt.Errorf(
			"%w: pull request number %d must be positive", ErrPullRequest, p.Number,
		)
	case !slices.Contains(validStates, p.State):
		return fmt.Errorf("%w: unknown state %q", ErrPullRequest, p.State)
	case !slices.Contains(validOrigins, p.Origin):
		return fmt.Errorf("%w: unknown origin %q", ErrPullRequest, p.Origin)
	case !slices.Contains(validMerges, p.Mergeable):
		return fmt.Errorf("%w: unknown mergeable %q", ErrPullRequest, p.Mergeable)
	case p.Additions < 0 || p.Deletions < 0 || p.ChangedFiles < 0:
		return fmt.Errorf("%w: negative diff count", ErrPullRequest)
	}
	return nil
}

func validatePullRequestItems(p PullRequest) error {
	for _, c := range p.Comments {
		if err := c.Validate(); err != nil {
			return err
		}
	}
	for _, r := range p.Reviews {
		if err := r.Validate(); err != nil {
			return err
		}
	}
	for _, cm := range p.Commits {
		if err := cm.Validate(); err != nil {
			return err
		}
	}
	for _, chk := range p.MergeCommitChecks {
		if err := chk.Validate(); err != nil {
			return err
		}
	}
	for _, req := range p.RequiredChecks {
		if err := req.Validate(); err != nil {
			return err
		}
	}
	return nil
}
