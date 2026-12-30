package client

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/repository"
)

// markVersion is bumped whenever new fields are added to GitHubPullRequest so
// the first poll after an upgrade refreshes every kept pull request.
const markVersion = 2

// marksQuery asks little about a repository's pull requests and main's pin,
// settings blob and required checks: the open ones, and all of them by when
// they last changed, newest first.
const marksQuery = `query($owner: String!, $name: String!, $open: String,
  $recent: String) {
  repository(owner: $owner, name: $name, followRenames: false) {
    main: ref(qualifiedName: "refs/heads/main") {
      target {
        ... on Commit {
          oid
          settings: file(path: ".zhongkui/config.toml") {
            type oid object { ... on Blob { oid text isBinary isTruncated } }
          }
        }
      }
      rules(first: 100) {
        totalCount pageInfo { hasNextPage }
        nodes {
          type
          parameters {
            ... on RequiredStatusChecksParameters {
              requiredStatusChecks { context integrationId }
            }
          }
        }
      }
      branchProtectionRule {
        requiresStatusChecks
        requiredStatusChecks { context app { databaseId } }
        requiredStatusCheckContexts
      }
      refUpdateRule { requiredStatusCheckContexts }
    }
    open: pullRequests(states: OPEN, first: 30, after: $open) {
      pageInfo { hasNextPage endCursor } nodes { ...mark }
    }
    recent: pullRequests(first: 20, after: $recent,
      orderBy: { field: UPDATED_AT, direction: DESC }) {
      pageInfo { hasNextPage endCursor }
      nodes { ...mark mergeCommit { statusCheckRollup { ...counts } } }
    }
  }
}
fragment mark on PullRequest {
  id state isDraft updatedAt headRefOid mergeable mergeStateStatus
  commits(last: 1) { nodes { commit { statusCheckRollup { ...counts } } } }
}
fragment counts on StatusCheckRollup { contexts {
  checkRunCountsByState { state count }
  statusContextCountsByState { state count }
} }`

// mark is what tells whether a pull request or main's rules/settings changed.
type mark struct {
	Version          int       `json:"v"`
	ID               string    `json:"id"`
	State            string    `json:"state"`
	IsDraft          bool      `json:"isDraft"`
	UpdatedAt        time.Time `json:"updatedAt"`
	HeadRefOID       string    `json:"headRefOid"`
	Mergeable        string    `json:"mergeable"`
	MergeStateStatus string    `json:"mergeStateStatus"`
	Commits          struct {
		Nodes []struct {
			Commit countedCommit `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	MergeCommit    *countedCommit             `json:"mergeCommit"`
	SettingsStatus mainbranch.SettingsStatus  `json:"settingsStatus,omitempty"`
	SettingsBlobID string                     `json:"settingsBlobId,omitempty"`
	RulesStatus    mainbranch.RulesStatus     `json:"rulesStatus,omitempty"`
	RequiredChecks []mainbranch.RequiredCheck `json:"requiredChecks,omitempty"`
}

// countedCommit is a commit, with how many checks are in each state.
type countedCommit struct {
	StatusCheckRollup *struct {
		Contexts struct {
			Runs     []stateCount `json:"checkRunCountsByState"`
			Statuses []stateCount `json:"statusContextCountsByState"`
		} `json:"contexts"`
	} `json:"statusCheckRollup"`
}

// stateCount is how many checks are in a state.
type stateCount struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

// sort puts the counts in the order of their states, since GitHub gives them in
// any order.
func (c countedCommit) sort() {
	if c.StatusCheckRollup == nil {
		return
	}
	contexts := c.StatusCheckRollup.Contexts
	for _, counts := range [][]stateCount{contexts.Runs, contexts.Statuses} {
		slices.SortFunc(counts, func(a, b stateCount) int {
			return cmp.Compare(a.State, b.State)
		})
	}
}

// text returns the mark as a text that stays the same while the pull request
// and the main branch's settings and required checks stay the same.
func (m *mark) text(branch mainbranch.Summary) ([]byte, error) {
	m.Version = markVersion
	m.SettingsStatus = branch.SettingsStatus
	m.SettingsBlobID = branch.SettingsBlobID
	m.RulesStatus = branch.RulesStatus
	m.RequiredChecks = branch.RequiredChecks
	for _, n := range m.Commits.Nodes {
		n.Commit.sort()
	}
	if m.MergeCommit != nil {
		m.MergeCommit.sort()
	}
	return json.Marshal(m)
}

// markPage is one page of a list of marks.
type markPage struct {
	PageInfo struct {
		HasNextPage bool   `json:"hasNextPage"`
		EndCursor   string `json:"endCursor"`
	} `json:"pageInfo"`
	Nodes []*mark `json:"nodes"`
}

// markPages are main's state plus one page each of open and recent pull
// requests.
type markPages struct {
	Main   *mainRef  `json:"main"`
	Open   *markPage `json:"open"`
	Recent *markPage `json:"recent"`
}

// reaches reports whether the recent ones' page reaches back to since. With no
// time, one page is enough.
func (p markPages) reaches(since time.Time) bool {
	nodes := p.Recent.Nodes
	return since.IsZero() ||
		len(nodes) > 0 && !nodes[len(nodes)-1].UpdatedAt.After(since)
}

// walk goes through the pages of one list.
type walk struct {
	// variable is the question's variable for where the next page starts.
	variable string
	done     bool
	asked    map[string]bool
}

// on goes on from page: it is done when enough came or the list ends, and
// otherwise sets where the next question goes on. A list that is done keeps its
// cursor, so its last page comes again.
func (w *walk) on(
	variables map[string]any, page *markPage, enough bool,
) error {
	info := page.PageInfo
	if w.done = w.done || enough || !info.HasNextPage; w.done {
		return nil
	}
	if info.EndCursor == "" || w.asked[info.EndCursor] {
		return errors.New("the response's next page has no new cursor")
	}
	w.asked[info.EndCursor] = true
	variables[w.variable] = info.EndCursor
	return nil
}

// PullRequestMarks returns a mark of each open pull request of repo,
// owner/name, and of each that changed since then, by its ID. With a zero since
// the other ones are only the newest few. A mark is a text that stays the same
// until the pull request or its main branch's settings or required checks
// change. A response that is not whole is an error, never a shorter list: a
// flow would take what is missing for closed.
func (c Client) PullRequestMarks(
	ctx context.Context, repo string, since time.Time,
) (map[string]string, error) {
	marks, _, err := c.pullRequestMarks(ctx, repo, since)
	return marks, err
}

// pullRequestMarks is the shared reader for PullRequestMarks and Query,
// returning both the versioned marks and the summary of the main branch.
func (c Client) pullRequestMarks(
	ctx context.Context, repo string, since time.Time,
) (map[string]string, mainbranch.Summary, error) {
	if !repository.Valid(repo) {
		return nil, mainbranch.Summary{}, fmt.Errorf("%q %w", repo,
			ErrRepository)
	}
	doing := "asking GitHub for the pull requests of " + repo
	owner, name, _ := strings.Cut(repo, "/")
	variables := map[string]any{"owner": owner, "name": name}
	marks := map[string]string{}
	var branch mainbranch.Summary
	gotMain := false
	open := walk{variable: "open", asked: map[string]bool{}}
	recent := walk{variable: "recent", asked: map[string]bool{}}
	for !open.done || !recent.done {
		pages, err := c.markPages(ctx, repo, variables)
		if err != nil {
			return nil, mainbranch.Summary{}, err
		}
		if !gotMain {
			branch, gotMain = pages.Main.parse(), true
		}
		err = addMarks(marks, pages.Open.Nodes, branch)
		if err == nil {
			err = addMarks(marks, pages.Recent.Nodes, branch)
		}
		if err == nil {
			err = open.on(variables, pages.Open, false)
		}
		if err == nil {
			err = recent.on(variables, pages.Recent, pages.reaches(since))
		}
		if err != nil {
			return nil, mainbranch.Summary{}, fmt.Errorf("%s: %w", doing, err)
		}
	}
	return marks, branch, nil
}

// markPages asks for a page of each list of repo.
func (c Client) markPages(
	ctx context.Context, repo string, variables map[string]any,
) (markPages, error) {
	doing := "asking GitHub for the pull requests of " + repo
	var data struct {
		Repository *markPages `json:"repository"`
	}
	if err := c.ask(ctx, marksQuery, variables, &data); err != nil {
		return markPages{}, fmt.Errorf("%s: %w", doing, err)
	}
	if data.Repository == nil {
		return markPages{}, errors.New("GitHub has no repository " +
			repo + " that this login can read")
	}
	pages := *data.Repository
	if pages.Open == nil || pages.Open.Nodes == nil ||
		pages.Recent == nil || pages.Recent.Nodes == nil {
		return markPages{}, errors.New(doing + ": the response has no list")
	}
	return pages, nil
}

// addMarks adds the mark of each of nodes to marks.
func addMarks(
	marks map[string]string, nodes []*mark, branch mainbranch.Summary,
) error {
	var failed error
	for _, m := range nodes {
		// A null is not a pull request that is gone.
		if m == nil {
			return errors.New("the response's list has a null")
		}
		if m.ID == "" {
			return errors.New("the response has a pull request without an ID")
		}
		text, err := m.text(branch)
		marks[m.ID], failed = string(text), errors.Join(failed, err)
	}
	return failed
}
