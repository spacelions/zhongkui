package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// marksQuery asks little about a repository's pull requests: the open ones,
// and all of them by when they last changed, newest first.
const marksQuery = `query($owner: String!, $name: String!, $open: String,
  $recent: String) {
  repository(owner: $owner, name: $name, followRenames: false) {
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

// mark is what tells whether a pull request has changed.
type mark struct {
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
	MergeCommit *countedCommit `json:"mergeCommit"`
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

// text returns the mark as a text that is the same as long as the pull request
// is.
func (m *mark) text() ([]byte, error) {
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

// markPages are a page of the open pull requests and one of the recent ones.
type markPages struct {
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
		return errors.New("the answer's next page has no new cursor")
	}
	w.asked[info.EndCursor] = true
	variables[w.variable] = info.EndCursor
	return nil
}

// PullRequestMarks returns a mark of each open pull request of repository,
// owner/name, and of each that changed since then, by its ID. With a zero since
// the other ones are only the newest few. A mark is a text that stays the same
// until the pull request changes. An answer that is not whole is an error,
// never a shorter list: a flow would take what is missing for closed.
func (c Client) PullRequestMarks(
	ctx context.Context, repository string, since time.Time,
) (map[string]string, error) {
	if !repositoryPattern.MatchString(repository) {
		return nil, fmt.Errorf("%q %w", repository, ErrRepository)
	}
	doing := "asking GitHub for the pull requests of " + repository
	owner, name, _ := strings.Cut(repository, "/")
	variables := map[string]any{"owner": owner, "name": name}
	marks := map[string]string{}
	open := walk{variable: "open", asked: map[string]bool{}}
	recent := walk{variable: "recent", asked: map[string]bool{}}
	for !open.done || !recent.done {
		pages, err := c.markPages(ctx, repository, variables)
		if err != nil {
			return nil, err
		}
		err = addMarks(marks, pages.Open.Nodes)
		if err == nil {
			err = addMarks(marks, pages.Recent.Nodes)
		}
		if err == nil {
			err = open.on(variables, pages.Open, false)
		}
		if err == nil {
			err = recent.on(variables, pages.Recent, pages.reaches(since))
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", doing, err)
		}
	}
	return marks, nil
}

// markPages asks for a page of each list of repository.
func (c Client) markPages(
	ctx context.Context, repository string, variables map[string]any,
) (markPages, error) {
	doing := "asking GitHub for the pull requests of " + repository
	var data struct {
		Repository *markPages `json:"repository"`
	}
	if err := c.ask(ctx, marksQuery, variables, &data); err != nil {
		return markPages{}, fmt.Errorf("%s: %w", doing, err)
	}
	if data.Repository == nil {
		return markPages{}, errors.New("GitHub has no repository " +
			repository + " that this login can read")
	}
	pages := *data.Repository
	if pages.Open == nil || pages.Open.Nodes == nil ||
		pages.Recent == nil || pages.Recent.Nodes == nil {
		return markPages{}, errors.New(doing + ": the answer has no list")
	}
	return pages, nil
}

// addMarks adds the mark of each of nodes to marks.
func addMarks(marks map[string]string, nodes []*mark) error {
	var failed error
	for _, m := range nodes {
		// A null is not a pull request that is gone.
		if m == nil {
			return errors.New("the answer's list has a null")
		}
		if m.ID == "" {
			return errors.New("the answer has a pull request without an ID")
		}
		text, err := m.text()
		marks[m.ID], failed = string(text), errors.Join(failed, err)
	}
	return failed
}
