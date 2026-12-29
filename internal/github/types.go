// Package github is zk's one front door to GitHub, an anti-corruption layer.
// Behind it, internal/github/internal/ speaks only GitHub's words: client
// calls GitHub and decodes its responses; response holds GitHub's own
// structs; pullrequest holds zk's readings of a pull request; mainbranch
// holds zk's summary of a repository's main branch; changes says what changed
// since the last poll; repository knows owner/name; and storage keeps rows.
// In front of it, zk sees only this file's types, in zk's words. Each
// command_ and query_ file is one piece that translates; cmd/zk hands each
// piece only to the part that needs it.
package github

import (
	"strconv"
	"strings"
	"time"
)

// Watch says since when a followed repository's changes count: Followed is
// when zk began to write them down, From when they count at this poll.
type Watch struct {
	Followed, From time.Time
}

// Poll is what one poll of GitHub asks with.
type Poll struct {
	// Repositories are those followed, each once; Watched, by lower-case name,
	// says since when their changes count, none for a repository not in it.
	Repositories []string
	Watched      map[string]Watch
	// ChangedSince is from when to ask for changed pull requests, or zero;
	// Asked when the poll began.
	ChangedSince time.Time
	Asked        time.Time
}

// Failure is why a poll of GitHub got no response, in zk's words.
type Failure struct {
	// Reason is the failure's text.
	Reason string
	// Until is when GitHub said to ask again, or zero.
	Until time.Time
	// BackOff is whether to wait longer each time: after a limit on requests
	// or a server error.
	BackOff bool
	// Redirected is whether GitHub sent zk elsewhere, which zk does not follow.
	Redirected bool
}

// PullRequest is a pull request as GitHub last returned it, in zk's words.
type PullRequest struct {
	// Repository is owner/name, as GitHub spells it.
	Repository string
	Number     int
	Title      string
	URL        string
	Body       string
	// State is whether it is open, merged or closed, or gone once GitHub no
	// longer returns it; "" for a state zk does not know.
	State PullRequestState
	Draft bool
	// Author is the login, "" for a deleted account; Head the latest commit.
	Author       string
	Head         string
	Additions    int
	Deletions    int
	ChangedFiles int
	CreatedAt    time.Time
	UpdatedAt    time.Time
	// Origin is whether it comes from another repository.
	Origin Origin
	// CutShort names the lists that GitHub cut short.
	CutShort []string
	Comments []Comment
	Reviews  []Review
	// Commits holds the latest commit, with its checks.
	Commits []Commit
	// RequiredChecks says how each check that its repository's main branch
	// requires stands on its latest commit; every read of PullRequestsQuery
	// fills it.
	RequiredChecks []RequiredCheckOutcome
}

// Key returns the name that zk knows the pull request by, owner/name#number in
// lower case: GitHub does not tell capitals apart in these names.
func (p PullRequest) Key() string {
	return strings.ToLower(p.Repository) + "#" + strconv.Itoa(p.Number)
}

// PullRequestState is whether a pull request is open, merged, closed or
// gone.
type PullRequestState string

// The states of a pull request.
const (
	PullRequestOpen   PullRequestState = "OPEN"
	PullRequestMerged PullRequestState = "MERGED"
	PullRequestClosed PullRequestState = "CLOSED"
	// PullRequestGone is one that GitHub no longer returns.
	PullRequestGone PullRequestState = "GONE"
)

// Origin is whether a pull request comes from another repository.
type Origin string

// The origins of a pull request; unknown for one kept before zk read it.
const (
	OriginUnknown Origin = ""
	OriginSame    Origin = "same"
	OriginFork    Origin = "fork"
)

// Comment is a comment on a pull request, or an inline one of a review.
type Comment struct {
	Author string
	Body   string
	// Path and Line are where an inline comment sits, Line nil when not given.
	Path      string
	Line      *int
	URL       string
	CreatedAt time.Time
}

// Review is a submitted review of a pull request.
type Review struct {
	ID          string
	Author      string
	State       string
	Body        string
	URL         string
	SubmittedAt time.Time
	// Commit is the SHA that it reviewed, or "".
	Commit string
	// Ours is whether zk's account submitted it: wrote it, and not as a draft.
	Ours     bool
	Comments []Comment
}

// Commit is a commit of a pull request, with its checks.
type Commit struct {
	SHA         string
	URL         string
	Headline    string
	CommittedAt time.Time
	// AuthorLogin and AuthorName are "" when GitHub gives none.
	AuthorLogin string
	AuthorName  string
	Checks      []Check
}

// CheckKind is what reported a check.
type CheckKind string

// The kinds of check: a GitHub App's run, which names the app, or a plain
// commit status.
const (
	CheckRun    CheckKind = "check_run"
	CheckStatus CheckKind = "status_context"
)

// Check is one attempt of a check on a commit.
type Check struct {
	Kind CheckKind
	// Name is the check run's name, or the status's context.
	Name string
	// App is the app's slug, and AppID its database ID, for a check run.
	App   string
	AppID int64
	// Status and Conclusion are a check run's, State a status's.
	Status      string
	Conclusion  string
	State       string
	CompletedAt time.Time
	CreatedAt   time.Time
	// URL is the check run's page or the status's target.
	URL string
}

// CheckOutcome is how a check that main requires stands on a pull request's
// latest commit, as GitHub reports it.
type CheckOutcome string

// The outcomes of a required check.
const (
	// CheckMissing: no run or status of it; CheckRunning: one is queued or
	// running.
	CheckMissing CheckOutcome = "missing"
	CheckRunning CheckOutcome = "running"
	// CheckPassed: the latest one passed; CheckFailed: it ended in FAILURE;
	// CheckFinished: it ended otherwise, as Text says.
	CheckPassed   CheckOutcome = "passed"
	CheckFailed   CheckOutcome = "failed"
	CheckFinished CheckOutcome = "finished"
	// CheckUnclear: no one of them is clearly the latest.
	CheckUnclear CheckOutcome = "unclear"
)

// RequiredCheckOutcome is how one check that main requires stands.
type RequiredCheckOutcome struct {
	Name    string
	Outcome CheckOutcome
	// Text is GitHub's outcome of the latest one, for CheckFinished.
	Text string
	// AllPassed and AllPassedOrFailed say, for CheckUnclear, whether every
	// one passed, or every one passed or ended in FAILURE.
	AllPassed, AllPassedOrFailed bool
}

// MainBranches is what zk knows of each followed repository's main branch,
// by lower-case owner/name.
type MainBranches map[string]MainBranch

// Of returns what m knows of repository's main branch, whatever its case,
// zero when nothing.
func (m MainBranches) Of(repository string) MainBranch {
	return m[strings.ToLower(repository)]
}

// MainBranch is what zk knows of a followed repository's main branch.
type MainBranch struct {
	SHA string
	// Settings and Rules say whether .zhongkui/config.toml and the required
	// checks were read, and SettingsText holds the settings; how each
	// required check stands is on each pull request.
	Settings     Settings
	SettingsText string
	Rules        Rules
}

// Settings is whether main's .zhongkui/config.toml was read.
type Settings string

// The states of main's settings.
const (
	SettingsUnknown    Settings = ""
	SettingsMissing    Settings = "missing"
	SettingsPresent    Settings = "present"
	SettingsUnreadable Settings = "unreadable"
)

// Rules is whether main's required checks were read.
type Rules string

// The states of main's rules.
const (
	RulesUnknown   Rules = ""
	RulesKnown     Rules = "known"
	RulesTruncated Rules = "truncated"
)

// CheckResult is how a check on a commit ended, as zk writes it to GitHub.
type CheckResult struct {
	Name    string
	HeadSHA string
	// Passed is whether the check passed; it is written as finished.
	Passed  bool
	Title   string
	Summary string
}

// Posted is a review that zk posted: its ID and link.
type Posted struct {
	ID  int64
	URL string
}
