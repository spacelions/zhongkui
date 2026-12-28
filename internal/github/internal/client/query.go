package client

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
)

// Look is what a look at GitHub is made with: what to ask about, and what was
// known before.
type Look struct {
	// Repositories are those followed, each once, whatever their case.
	Repositories []string
	// Watched has, by its name in lower case, since when the changes of each
	// repository count. One that it does not have is looked at for the first
	// time, and gives no change.
	Watched map[string]Watch
	// ChangedSince is from when to ask for the pull requests that changed, or
	// the zero time.
	ChangedSince time.Time
	// Seen is the mark of each pull request at the last look, by its ID.
	Seen map[string]string
	// Open are the stored open pull requests of Repositories.
	Open []PullRequest
	// Stored returns those of these that are stored, as they were.
	Stored func(these []PullRequest) ([]PullRequest, error)
}

// Answer is what a look at GitHub brings.
type Answer struct {
	// PullRequests are those to keep, and Changes what changed in them.
	PullRequests []PullRequest
	Changes      []Change
	// Seen is the mark of each pull request now, for the next look.
	Seen map[string]string
	// Main holds each repository's main pin, settings and required checks
	// from this look, by the repository name in lower case.
	Main map[string]RepositoryMain
}

// goneState is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const goneState = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", goneState: "gone from GitHub",
}

// Closed says why the pull request is not an open one any more, or "".
func (p PullRequest) Closed() string {
	return closedAs[p.State]
}

// Query asks GitHub for the pull requests of the repositories that changed,
// for incomplete cached reads and for stored open ones that have no mark, and
// compares them with what is stored. An error of Stored is returned as it is.
func (c Client) Query(ctx context.Context, look Look) (Answer, error) {
	seen, first, main, err := c.marks(ctx, look)
	if err != nil {
		return Answer{}, err
	}
	// The marks of a repository that is looked at for the first time do not
	// count: every one of its pull requests is asked for in full.
	before := maps.Clone(look.Seen)
	for id := range first {
		delete(before, id)
	}
	pullRequests, err := c.changed(ctx, seen, before, look.Open, main)
	if err != nil {
		return Answer{}, err
	}
	stored, err := look.Stored(pullRequests)
	if err != nil {
		return Answer{}, err
	}
	changes := changesOf(stored, pullRequests, look.Watched)
	keepMergeable(pullRequests, stored)
	return Answer{
		PullRequests: pullRequests, Changes: changes, Seen: seen, Main: main,
	}, nil
}

// keepMergeable keeps what was stored of whether an open pull request can be
// merged while GitHub does not know: it says so as it works it out, and the
// same conflict would be noted again.
func keepMergeable(pullRequests, stored []PullRequest) {
	before := map[string]string{}
	for _, p := range stored {
		before[p.Key()] = p.Mergeable
	}
	for i, p := range pullRequests {
		known := before[p.Key()]
		if p.State == "OPEN" && p.Mergeable == "UNKNOWN" && known != "" {
			pullRequests[i].Mergeable = known
		}
	}
}

// marks asks GitHub, one repository after the other, for a mark of each pull
// request that is open or changed and for main's pin, settings and rules. For
// a repository looked at for the first time, only the open ones and the newest
// few are asked for, and first holds their IDs.
func (c Client) marks(
	ctx context.Context, look Look,
) (all, first map[string]string, main map[string]RepositoryMain, err error) {
	all, first = map[string]string{}, map[string]string{}
	main = map[string]RepositoryMain{}
	for _, repository := range look.Repositories {
		key := strings.ToLower(repository)
		_, before := look.Watched[key]
		since := look.ChangedSince
		if !before {
			since = time.Time{}
		}
		marks, repoMain, err := c.pullRequestMarks(ctx, repository, since)
		if err != nil {
			return nil, nil, nil, err
		}
		main[key] = repoMain
		maps.Copy(all, marks)
		if !before {
			maps.Copy(first, marks)
		}
	}
	return all, first, main, nil
}

// changed asks GitHub in full for each pull request whose mark changed, each
// cached open pull request that lacks complete read metadata when main is
// known, and stored open ones that have no mark.
func (c Client) changed(
	ctx context.Context, seen, before map[string]string,
	stored []PullRequest, main map[string]RepositoryMain,
) ([]PullRequest, error) {
	ask := map[string]bool{}
	for id := range seen {
		if seen[id] != before[id] {
			ask[id] = true
		}
	}
	var missing []PullRequest
	for _, p := range stored {
		if _, there := seen[p.ID]; !there {
			missing = append(missing, p)
			ask[p.ID] = true
		} else if needsRefresh(p, main) {
			ask[p.ID] = true
		}
	}
	// With no ID, nothing is asked.
	ids := slices.Sorted(maps.Keys(ask))
	all, err := c.PullRequestsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	returned := map[string]bool{}
	for _, p := range all {
		returned[p.ID] = true
	}
	for _, id := range ids {
		if !returned[id] {
			delete(seen, id)
		}
	}
	for _, p := range missing {
		if !returned[p.ID] {
			p.State = goneState
			all = append(all, p)
		}
	}
	return all, nil
}

// needsRefresh reports whether a cached open pull request lacks fields
// required for review decisions when GitHub supplied main's current pin.
func needsRefresh(p PullRequest, main map[string]RepositoryMain) bool {
	if main[strings.ToLower(p.Repository.NameWithOwner)].SHA == "" {
		return false
	}
	return p.IsCrossRepository == nil ||
		p.HeadRefOID != "" && len(p.Commits.Nodes) == 0
}

// mainRef is the GraphQL wire shape of main: ref(qualifiedName: ...).
type mainRef struct {
	Target *struct {
		OID      string          `json:"oid"`
		Settings json.RawMessage `json:"settings"`
	} `json:"target"`
	Rules                *rulesPage            `json:"rules"`
	BranchProtectionRule *branchProtectionRule `json:"branchProtectionRule"`
	RefUpdateRule        *refUpdateRule        `json:"refUpdateRule"`
}

type rulesPage struct {
	TotalCount int `json:"totalCount"`
	PageInfo   struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pageInfo"`
	Nodes []*refRule `json:"nodes"`
}

type refRule struct {
	Type       string `json:"type"`
	Parameters *struct {
		RequiredStatusChecks *[]struct {
			Context       string `json:"context"`
			IntegrationID *int64 `json:"integrationId"`
		} `json:"requiredStatusChecks"`
	} `json:"parameters"`
}

type classicCheck struct {
	Context string `json:"context"`
	App     *struct {
		DatabaseID int64 `json:"databaseId"`
	} `json:"app"`
}

type branchProtectionRule struct {
	RequiresStatusChecks bool            `json:"requiresStatusChecks"`
	RequiredStatusChecks *[]classicCheck `json:"requiredStatusChecks"`
	Contexts             *[]string       `json:"requiredStatusCheckContexts"`
}

type refUpdateRule struct {
	RequiredStatusCheckContexts []string `json:"requiredStatusCheckContexts"`
}

// parse turns the GraphQL main ref into a RepositoryMain. Missing, malformed
// or truncated evidence never produces a known empty rule set.
func (r *mainRef) parse() RepositoryMain {
	if r == nil || r.Target == nil || r.Target.OID == "" {
		return RepositoryMain{}
	}
	status, blobID, text := parseSettings(r.Target.Settings)
	rulesStatus, checks := parseRules(r)
	return RepositoryMain{
		SHA:            r.Target.OID,
		SettingsStatus: status,
		SettingsBlobID: blobID,
		SettingsText:   text,
		RulesStatus:    rulesStatus,
		RequiredChecks: checks,
	}
}

// parseRules extracts sorted required status checks from active ref rules and
// classic branch protection.
func parseRules(r *mainRef) (RulesStatus, []RequiredCheck) {
	if r.Rules == nil || r.Rules.Nodes == nil {
		return RulesUnknown, nil
	}
	if r.Rules.PageInfo.HasNextPage ||
		r.Rules.TotalCount > len(r.Rules.Nodes) {
		return RulesTruncated, nil
	}
	checks, ok := extractRefChecks(r.Rules.Nodes)
	if !ok {
		return RulesUnknown, nil
	}
	checks, ok = mergeBranchProtection(
		checks, r.BranchProtectionRule, r.RefUpdateRule,
	)
	if !ok {
		return RulesUnknown, nil
	}
	slices.SortFunc(checks, func(a, b RequiredCheck) int {
		return cmp.Or(
			cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.AppID, b.AppID),
		)
	})
	return RulesKnown, slices.Compact(checks)
}
