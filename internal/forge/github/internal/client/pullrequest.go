package client

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/repository"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/translate"
	"github.com/spacelions/zhongkui/internal/httpapi"
)

// pullRequestFields is all that zk asks about a pull request.
var pullRequestFields = `
fragment pullRequest on PullRequest {
  id number title url body state isDraft updatedAt headRefOid
  isCrossRepository additions deletions changedFiles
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
    totalCount pageInfo { hasPreviousPage }
    nodes { createdAt body author { login } id url }
  }
  reviews(last: 100,
    states: [` + strings.Join(translate.SubmittedStates, ", ") + `]) {
    totalCount pageInfo { hasPreviousPage }
    nodes {
      submittedAt state body author { login } id url
      viewerDidAuthor commit { oid }
      comments(last: 100) {
        totalCount pageInfo { hasPreviousPage }
        nodes { createdAt path line body author { login } id url }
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
    totalCount pageInfo { hasPreviousPage }
    nodes {
      ... on CheckRun {
        name status conclusion startedAt completedAt databaseId
        checkSuite {
          app { slug databaseId }
          workflowRun { event workflow { name } }
        }
        id permalink
      }
      ... on StatusContext {
        context state createdAt id targetUrl creator { login }
      }
    }
  }
}`

var byIDQuery = `query($ids: [ID!]!) {
  nodes(ids: $ids) { ...pullRequest }
}` + pullRequestFields

// atOnce is how many pull requests one question asks by ID.
const atOnce = 10

// PullRequestsByID returns the pull requests with these IDs of GitHub's, open
// or not, translated immediately into forge.PullRequest values. One that
// GitHub does not return is left out.
func (c Client) PullRequestsByID(
	ctx context.Context, ids []string,
) ([]forge.PullRequest, error) {
	const doing = "asking GitHub for pull requests"
	var all []forge.PullRequest
	for some := range slices.Chunk(ids, atOnce) {
		var data struct {
			Nodes []*response.GitHubPullRequest `json:"nodes"`
		}
		err := c.ask(ctx, byIDQuery, map[string]any{"ids": some}, &data)
		if err == nil && data.Nodes == nil {
			err = errors.New("the response has no list")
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

// whole translates nodes and adds them to all, skipping nil entries. One
// without an ID, a number or a valid repository is an error.
func whole(
	all []forge.PullRequest, nodes []*response.GitHubPullRequest,
) ([]forge.PullRequest, error) {
	for _, p := range nodes {
		if p == nil {
			continue
		}
		if p.ID == "" || p.Number < 1 ||
			!repository.Valid(p.Repository.NameWithOwner) {
			return nil, errors.New("the response has a pull request without " +
				"an ID, a number or a repository")
		}
		built, err := translate.PullRequest(*p)
		if err != nil {
			return nil, err
		}
		all = append(all, built)
	}
	return all, nil
}

// ask sends question with variables, and decodes the data of GitHub's
// response into data. GitHub gives a thing that is not there as null, with an
// error of the type NOT_FOUND, so that type alone is passed over. Any other
// error fails the whole response, even when data came with it: it may be a
// part only.
func (c Client) ask(
	ctx context.Context, question string, variables map[string]any, data any,
) error {
	body, err := c.call(ctx, httpapi.Call{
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
	if err := json.Unmarshal(body, &reply); err != nil {
		return errors.New("the response is not GitHub's JSON")
	}
	return nil
}

// carriedError returns the message of the first error in GitHub's GraphQL
// response that fails it, and whether there is one.
func carriedError(body []byte) (string, bool) {
	var reply struct {
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", false
	}
	for _, e := range reply.Errors {
		if e.Type != "NOT_FOUND" {
			return cmp.Or(e.Message, e.Type, "an unnamed error"), true
		}
	}
	return "", false
}
