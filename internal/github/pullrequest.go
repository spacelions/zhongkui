package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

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
    totalCount nodes { createdAt body author { login } id url }
  }
  reviews(last: 100,
    states: [APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED]) {
    totalCount
    nodes {
      submittedAt state body author { login } id url
      comments(last: 100) {
        totalCount nodes { createdAt path line body author { login } id url }
      }
    }
  }
  commits(last: 1) { nodes { commit {
    statusCheckRollup { ...checks }
    oid url messageHeadline committedDate author { name user { login } }
  } } }
  mergeCommit { statusCheckRollup { ...checks } }
  createdAt
  timelineItems(last: 1, itemTypes: [CLOSED_EVENT]) {
    nodes { ... on ClosedEvent { actor { login } createdAt url } }
  }
}
fragment checks on StatusCheckRollup {
  contexts(last: 100) {
    totalCount
    nodes {
      ... on CheckRun {
        name status conclusion startedAt completedAt
        checkSuite { app { slug } workflowRun { event workflow { name } } }
        id permalink
      }
      ... on StatusContext {
        context state createdAt id targetUrl creator { login }
      }
    }
  }
}`

const byIDQuery = `query($ids: [ID!]!) {
  nodes(ids: $ids) { ...pullRequest }
}` + pullRequestFields

// atOnce is how many pull requests one question asks by ID.
const atOnce = 10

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
		Refused: carriedError,
	})
	if err != nil {
		return err
	}
	reply := struct {
		Data any `json:"data"`
	}{Data: data}
	if err := json.Unmarshal(answer, &reply); err != nil {
		return errors.New("the answer is not GitHub's JSON")
	}
	return nil
}

// carriedError returns the message of the first error in GitHub's GraphQL
// answer that fails it, and whether there is one.
func carriedError(answer []byte) (string, bool) {
	var reply struct {
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(answer, &reply); err != nil {
		return "", false
	}
	for _, e := range reply.Errors {
		if e.Type != "NOT_FOUND" {
			return cmp.Or(e.Message, e.Type, "an unnamed error"), true
		}
	}
	return "", false
}
