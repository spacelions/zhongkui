package client

import (
	"bytes"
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

// SubmittedStates are the states of a review that has been submitted; zk
// asks GitHub for reviews in these states only.
var SubmittedStates = []string{
	"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
}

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
    states: [` + strings.Join(SubmittedStates, ", ") + `]) {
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

// parseSettings decodes main's .zhongkui/config.toml tree entry.
func parseSettings(raw json.RawMessage) (SettingsStatus, string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return SettingsUnknown, "", ""
	}
	if string(trimmed) == "null" {
		return SettingsMissing, "", ""
	}
	var entry struct {
		Type   string `json:"type"`
		OID    string `json:"oid"`
		Object *struct {
			OID         string  `json:"oid"`
			Text        *string `json:"text"`
			IsBinary    bool    `json:"isBinary"`
			IsTruncated bool    `json:"isTruncated"`
		} `json:"object"`
	}
	if err := json.Unmarshal(trimmed, &entry); err != nil ||
		entry.Type != "blob" || entry.Object == nil ||
		entry.Object.IsBinary || entry.Object.IsTruncated ||
		entry.Object.Text == nil {
		return SettingsUnreadable, "", ""
	}
	blobID := cmp.Or(entry.Object.OID, entry.OID)
	if blobID == "" {
		return SettingsUnreadable, "", ""
	}
	return SettingsPresent, blobID, *entry.Object.Text
}

// extractRefChecks collects required status checks from active ruleset rules.
func extractRefChecks(nodes []*refRule) ([]RequiredCheck, bool) {
	var checks []RequiredCheck
	for _, n := range nodes {
		if n == nil {
			return nil, false
		}
		if n.Type != "REQUIRED_STATUS_CHECKS" {
			continue
		}
		if n.Parameters == nil || n.Parameters.RequiredStatusChecks == nil {
			return nil, false
		}
		for _, sc := range *n.Parameters.RequiredStatusChecks {
			if sc.Context == "" {
				return nil, false
			}
			var appID int64
			if sc.IntegrationID != nil && *sc.IntegrationID > 0 {
				appID = *sc.IntegrationID
			}
			checks = append(checks, RequiredCheck{
				Name: sc.Context, AppID: appID,
			})
		}
	}
	return checks, true
}

// mergeBranchProtection adds classic branch protection checks when readable,
// or reports false if classic protection could add unreadable checks.
func mergeBranchProtection(
	checks []RequiredCheck, bp *branchProtectionRule, ref *refUpdateRule,
) ([]RequiredCheck, bool) {
	if bp == nil {
		return checks, ref == nil || len(ref.RequiredStatusCheckContexts) == 0
	}
	if !bp.RequiresStatusChecks {
		return checks, true
	}
	if bp.RequiredStatusChecks == nil && bp.Contexts == nil {
		return nil, false
	}
	checks, seen, ok := appendClassicChecks(checks, bp.RequiredStatusChecks)
	if !ok {
		return nil, false
	}
	return appendClassicContexts(checks, seen, bp.Contexts)
}

func appendClassicChecks(
	checks []RequiredCheck, list *[]classicCheck,
) ([]RequiredCheck, map[string]bool, bool) {
	seen := map[string]bool{}
	if list == nil {
		return checks, seen, true
	}
	for _, sc := range *list {
		if sc.Context == "" {
			return nil, nil, false
		}
		var appID int64
		if sc.App != nil && sc.App.DatabaseID > 0 {
			appID = sc.App.DatabaseID
		}
		checks = append(checks, RequiredCheck{Name: sc.Context, AppID: appID})
		seen[sc.Context] = true
	}
	return checks, seen, true
}

func appendClassicContexts(
	checks []RequiredCheck, seen map[string]bool, contexts *[]string,
) ([]RequiredCheck, bool) {
	if contexts == nil {
		return checks, true
	}
	for _, name := range *contexts {
		if name == "" {
			return nil, false
		}
		if !seen[name] {
			checks = append(checks, RequiredCheck{Name: name})
		}
	}
	return checks, true
}
