package testutil

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
)

// The answers of FakeGitHub, in GitHub's words: what zk's poll asks of
// GitHub's GraphQL API, and nothing more.

// nodesField is the name of the entries of a list in GitHub's answers.
const nodesField = "nodes"

// id returns GitHub's ID of r's pull request number.
func (r *fakeRepository) id(number int) string {
	return "PR_" + r.name + "_" + strconv.Itoa(number)
}

// marks returns the answer about r to the question for marks: its main
// branch, its open pull requests, and all of them, the latest changed first,
// each on one page. A nil r is a repository that the login cannot read.
func (r *fakeRepository) marks() any {
	if r == nil {
		return nil
	}
	all := slices.SortedFunc(maps.Values(r.pullRequests),
		func(a, b fakePullRequest) int { return b.updated.Compare(a.updated) })
	open, recent := []any{}, []any{}
	for _, p := range all {
		mark := map[string]any{
			"id": r.id(p.Number), "state": state(p.GitHubPullRequest),
			"isDraft": false, "updatedAt": p.updated, "headRefOid": p.Head,
			"mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN",
			"commits": map[string]any{nodesField: []any{}},
		}
		if state(p.GitHubPullRequest) == "OPEN" {
			open = append(open, mark)
		}
		recent = append(recent, mark)
	}
	return map[string]any{
		"main": r.main.answer(), "open": page(open), "recent": page(recent),
	}
}

// page returns nodes as one page of a list, the last one.
func page(nodes []any) map[string]any {
	return map[string]any{
		"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
		nodesField: nodes,
	}
}

// state returns p's state as GitHub gives it.
func state(p GitHubPullRequest) string {
	return cmp.Or(p.State, "OPEN")
}

// answer returns m as GitHub gives main, null when it has no commit.
func (m GitHubMain) answer() any {
	if m.SHA == "" {
		return nil
	}
	var settings any
	if m.Settings != "" {
		sum := sha256.Sum256([]byte(m.Settings))
		blob := hex.EncodeToString(sum[:20])
		settings = map[string]any{
			"type": "blob", "oid": blob, "object": map[string]any{
				"oid": blob, "text": m.Settings,
				"isBinary": false, "isTruncated": false,
			},
		}
	}
	rules := []any{}
	if len(m.Required) > 0 {
		required := make([]any, 0, len(m.Required))
		for _, c := range m.Required {
			check := map[string]any{"context": c.Name, "integrationId": nil}
			if c.AppID != 0 {
				check["integrationId"] = c.AppID
			}
			required = append(required, check)
		}
		rules = append(rules, map[string]any{
			"type": "REQUIRED_STATUS_CHECKS", "parameters": map[string]any{
				"requiredStatusChecks": required,
			},
		})
	}
	return map[string]any{
		"target": map[string]any{"oid": m.SHA, "settings": settings},
		"rules": map[string]any{
			"totalCount": len(rules),
			"pageInfo":   map[string]any{"hasNextPage": false},
			nodesField:   rules,
		},
		"branchProtectionRule": nil, "refUpdateRule": nil,
	}
}

// full returns p, of r, as GitHub answers a question for it by its ID.
func (r *fakeRepository) full(p fakePullRequest) map[string]any {
	answer := map[string]any{
		"id": r.id(p.Number), "number": p.Number, "title": p.Title,
		"state": state(p.GitHubPullRequest), "isDraft": false,
		"createdAt": p.Created, "updatedAt": p.updated,
		"mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN",
		"repository": map[string]any{"nameWithOwner": r.name},
		"commits":    map[string]any{nodesField: []any{}},
	}
	if p.Origin != "" {
		answer["isCrossRepository"] = p.Origin == "fork"
	}
	if p.Head == "" {
		return answer
	}
	answer["headRefOid"] = p.Head
	checks := make([]any, 0, len(p.Checks))
	for i, c := range p.Checks {
		check := map[string]any{
			"name": c.Name, "status": "IN_PROGRESS", "databaseId": i + 1,
			"checkSuite": map[string]any{
				"app": map[string]any{"databaseId": c.AppID},
			},
		}
		if c.Conclusion != "" {
			check["status"], check["conclusion"] = "COMPLETED", c.Conclusion
			check["completedAt"] = c.CompletedAt
		}
		checks = append(checks, check)
	}
	answer["commits"] = map[string]any{nodesField: []any{map[string]any{
		"commit": map[string]any{
			"oid": p.Head, "statusCheckRollup": map[string]any{
				"contexts": map[string]any{
					"totalCount": len(checks), nodesField: checks,
				},
			},
		},
	}}}
	return answer
}
