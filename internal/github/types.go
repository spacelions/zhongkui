// Package github is zk's one front door to GitHub, an anti-corruption layer:
// behind it, internal/github/internal/ speaks only GitHub's words (client,
// storage); in front of it, zk sees only this file's shapes, in zk's words.
// Each command_ and query_ file is one piece that translates; cmd/zk hands
// each piece only to the part that needs it.
package github

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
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
	// Asked when the poll began; Last the record of the last look.
	ChangedSince time.Time
	Asked        time.Time
	Last         store.Look
}

// Polled is what a poll brings: the answers to keep with the look, and the
// marks of what was seen and main metadata, as the look record keeps them.
type Polled struct {
	Answers []store.Answer
	Seen    map[string]string
	Main    map[string]json.RawMessage
}

// PullRequest is a pull request as GitHub last answered for it, in zk's words.
type PullRequest struct {
	// Repository is owner/name, as GitHub spells it.
	Repository string
	Number     int
	Title      string
	URL        string
	Body       string
	// State is OPEN, MERGED, CLOSED, or GONE once GitHub no longer returns it.
	State string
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
}

// Key returns the name that zk knows the pull request by, owner/name#number in
// lower case: GitHub does not tell capitals apart in these names.
func (p PullRequest) Key() string {
	return strings.ToLower(p.Repository) + "#" + strconv.Itoa(p.Number)
}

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
	// Ours is whether zk's account wrote it.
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
	StartedAt   time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	// URL is the check run's page or the status's target.
	URL        string
	DatabaseID int64
}

// Main is what zk knows of a followed repository's main branch.
type Main struct {
	SHA string
	// Settings and Rules say whether .zhongkui/config.toml and the required
	// checks were read, and SettingsText and RequiredChecks hold them.
	Settings       Settings
	SettingsText   string
	Rules          Rules
	RequiredChecks []RequiredCheck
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

// RequiredCheck is a check that main requires; AppID is the app's database ID
// when it must come from one app, or 0.
type RequiredCheck struct {
	Name  string
	AppID int64
}

// CheckResult is how a check on a commit ended, as zk writes it to GitHub.
type CheckResult struct {
	Name       string
	HeadSHA    string
	Status     string
	Conclusion string
	Title      string
	Summary    string
}

// Posted is a review that zk posted: its ID and link.
type Posted struct {
	ID  int64
	URL string
}
