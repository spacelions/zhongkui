package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/httpapi"
)

// pullRequestFields is all that zk asks about a pull request.
const pullRequestFields = `
fragment pullRequest on PullRequest {
  id number title url body state isDraft updatedAt headRefOid
  additions deletions changedFiles
  mergeable mergeStateStatus reviewDecision
  repository {
    nameWithOwner viewerPermission
    rulesets(first: 5, includeParents: true) { nodes {
      target enforcement
      bypassActors(first: 10) { nodes { repositoryRoleName } }
    } }
  }
  author { login }
  comments(last: 100) {
    totalCount nodes { createdAt body author { login } }
  }
  reviews(last: 100,
    states: [APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED]) {
    totalCount
    nodes {
      submittedAt state body author { login }
      comments(last: 100) {
        totalCount nodes { createdAt path line body author { login } }
      }
    }
  }
  commits(last: 1) { nodes { commit { statusCheckRollup {
    contexts(last: 100) {
      totalCount
      nodes {
        ... on CheckRun {
          name status conclusion startedAt completedAt
          checkSuite { app { slug } workflowRun { event workflow { name } } }
        }
        ... on StatusContext { context state createdAt }
      }
    }
  } } } }
}`

const openQuery = `query($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name, followRenames: false) {
    pullRequests(states: OPEN, first: 10, after: $after) {
      pageInfo { hasNextPage endCursor } nodes { ...pullRequest }
    }
  }
}` + pullRequestFields

const byIDQuery = `query($ids: [ID!]!) {
  nodes(ids: $ids) { ...pullRequest }
}` + pullRequestFields

// atOnce is how many pull requests one question asks by ID.
const atOnce = 10

// openPage is one page of a repository's open pull requests.
type openPage struct {
	PageInfo struct {
		HasNextPage bool   `json:"hasNextPage"`
		EndCursor   string `json:"endCursor"`
	} `json:"pageInfo"`
	Nodes []*PullRequest `json:"nodes"`
}

// OpenPullRequests returns the open pull requests of repository, owner/name.
// An answer that is not whole is an error, never a shorter list: a flow would
// take what is missing for closed.
func (c Client) OpenPullRequests(
	ctx context.Context, repository string,
) ([]PullRequest, error) {
	if !repositoryPattern.MatchString(repository) {
		return nil, fmt.Errorf("%q %w", repository, ErrRepository)
	}
	doing := "asking GitHub for the pull requests of " + repository
	owner, name, _ := strings.Cut(repository, "/")
	variables := map[string]any{"owner": owner, "name": name}
	var all []PullRequest
	asked := map[string]bool{"": true}
	for {
		page, err := c.openPage(ctx, repository, variables)
		if err != nil {
			return nil, err
		}
		// A null among the open ones is not a pull request that is gone.
		if slices.Contains(page.Nodes, nil) {
			return nil, errors.New(doing + ": the answer's list has a null")
		}
		if all, err = whole(all, page.Nodes); err != nil {
			return nil, fmt.Errorf("%s: %w", doing, err)
		}
		info := page.PageInfo
		if !info.HasNextPage {
			return all, nil
		}
		if asked[info.EndCursor] {
			return nil, errors.New(
				doing + ": the answer's next page has no new cursor",
			)
		}
		asked[info.EndCursor] = true
		variables["after"] = info.EndCursor
	}
}

// openPage asks for one page of the open pull requests of repository.
func (c Client) openPage(
	ctx context.Context, repository string, variables map[string]any,
) (openPage, error) {
	doing := "asking GitHub for the pull requests of " + repository
	var data struct {
		Repository *struct {
			PullRequests *openPage `json:"pullRequests"`
		} `json:"repository"`
	}
	if err := c.ask(ctx, openQuery, variables, &data); err != nil {
		return openPage{}, fmt.Errorf("%s: %w", doing, err)
	}
	if data.Repository == nil {
		return openPage{}, errors.New("GitHub has no repository " +
			repository + " that this login can read")
	}
	page := data.Repository.PullRequests
	if page == nil || page.Nodes == nil {
		return openPage{}, errors.New(doing + ": the answer has no list")
	}
	return *page, nil
}

// PullRequestsByID returns the pull requests with these IDs of GitHub's, open
// or not. One that GitHub does not return is left out.
func (c Client) PullRequestsByID(
	ctx context.Context, ids []string,
) ([]PullRequest, error) {
	const doing = "asking GitHub for pull requests"
	var all []PullRequest
	for some := range slices.Chunk(ids, atOnce) {
		var data struct {
			Nodes []*PullRequest `json:"nodes"`
		}
		err := c.ask(ctx, byIDQuery, map[string]any{"ids": some}, &data)
		if err == nil && data.Nodes == nil {
			err = errors.New("the answer has no list")
		}
		if err == nil {
			all, err = whole(all, data.Nodes)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", doing, err)
		}
	}
	return all, nil
}

// whole adds nodes to all, but for each that is nil. One without an ID, a
// number or a repository is an error.
func whole(all []PullRequest, nodes []*PullRequest) ([]PullRequest, error) {
	for _, p := range nodes {
		if p == nil {
			continue
		}
		if p.ID == "" || p.Number < 1 ||
			!repositoryPattern.MatchString(p.Repository.NameWithOwner) {
			return nil, errors.New("the answer has a pull request without " +
				"an ID, a number or a repository")
		}
		all = append(all, *p)
	}
	return all, nil
}

// ask sends question with variables, and decodes the data of GitHub's answer
// into data. GitHub gives a thing that is not there as null, with an error of
// the type NOT_FOUND, so that type alone is passed over. Any other error fails
// the whole answer, even when data came with it: it may be a part only.
func (c Client) ask(
	ctx context.Context, question string, variables map[string]any, data any,
) error {
	answer, err := c.call(ctx, httpapi.Call{
		Path: "/graphql",
		Body: struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}{question, variables},
		Status:  http.StatusOK,
		Message: message,
	})
	if err != nil {
		return err
	}
	reply := struct {
		Data   any `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}{Data: data}
	if err := json.Unmarshal(answer, &reply); err != nil {
		return errors.New("the answer is not GitHub's JSON")
	}
	for _, e := range reply.Errors {
		if e.Type != "NOT_FOUND" {
			return errors.New(cmp.Or(e.Message, e.Type, "an unnamed error"))
		}
	}
	return nil
}
