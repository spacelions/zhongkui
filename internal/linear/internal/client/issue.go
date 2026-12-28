package client

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"
)

const projectsQuery = `query($after: String) {
  list: projects(first: 250, after: $after) {
    pageInfo { hasNextPage endCursor } nodes { id name }
  }
}`

const linkingQuery = `query($url: String!, $after: String) {
  list: attachments(first: 250, after: $after,
    filter: { url: { containsIgnoreCase: $url } }) {
    pageInfo { hasNextPage endCursor }
    nodes { issue { id project { id name } } }
  }
}`

const commentFields = `
          body createdAt
          user { name } botActor { name } externalUser { name }
          id url editedAt sourceActor { name } parent { id }`

const issuesQuery = `query($filter: IssueFilter!, $archived: Boolean!,
  $first: Int!, $each: Int!, $after: String) {
  list: issues(filter: $filter, includeArchived: $archived,
    first: $first, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id identifier title url description priorityLabel archivedAt
      state { name type } project { id name } projectMilestone { name id }
      createdAt addedToProjectAt creator { name }
      stateHistory(last: $each) {
        pageInfo { hasPreviousPage }
        nodes { startedAt endedAt state { name type } }
      }
      relations(first: $each) {
        pageInfo { hasNextPage } nodes { type relatedIssue { identifier } }
      }
      inverseRelations(first: $each) {
        pageInfo { hasNextPage } nodes { type issue { identifier } }
      }
      attachments(first: $each) { pageInfo { hasNextPage } nodes { url id } }
      comments(first: $each) {
        pageInfo { hasNextPage endCursor }
        nodes {` + commentFields + `
        }
      }
    }
  }
}`

const commentsQuery = `query($id: ID!, $after: String) {
  list: comments(filter: { issue: { id: { eq: $id } } },
    first: 250, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {` + commentFields + `
    }
  }
}`

// The issues of one question, and how many entries of each of an issue's lists
// come with it. An issue whose list goes on is asked for again alone, with
// more. Linear caps one query at 10,000 complexity points: at 20 issues with
// 30 entries across five child connections (including stateHistory and
// comments with parent), static complexity stays near 9,130.
const (
	issuesPerPage = 20
	entriesEach   = 30
	entriesAlone  = 250
)

// Projects returns all projects.
func (c Client) Projects(ctx context.Context, key string) ([]Project, error) {
	return pages[Project](ctx, c, key, question{
		doing: "asking Linear for projects", query: projectsQuery,
	})
}

// LinkingIssues returns the issues that link a pull request of repository,
// which is owner/name: each one's project, by the issue's ID.
func (c Client) LinkingIssues(
	ctx context.Context, key, repository string,
) (map[string]Project, error) {
	type link struct {
		Issue struct {
			ID      string  `json:"id"`
			Project Project `json:"project"`
		} `json:"issue"`
	}
	links, err := pages[link](ctx, c, key, question{
		doing: "asking Linear which issues link the pull requests",
		query: linkingQuery,
		variables: map[string]any{
			"url": "//github.com/" + repository + "/pull/",
		},
	})
	if err != nil {
		return nil, err
	}
	projects := map[string]Project{}
	for _, l := range links {
		projects[l.Issue.ID] = l.Issue.Project
	}
	return projects, nil
}

// OpenIssues returns the unfinished issues of the projects, and, unless since
// is zero, those that changed or got a comment, or a change to one, since then.
func (c Client) OpenIssues(
	ctx context.Context, key string, projectIDs []string, since time.Time,
) ([]Issue, error) {
	filter := map[string]any{
		"project": map[string]any{"id": map[string]any{"in": projectIDs}},
	}
	unfinished := map[string]any{"state": map[string]any{
		"type": map[string]any{
			"nin": []string{"completed", "canceled", "duplicate"},
		},
	}}
	if since.IsZero() {
		maps.Copy(filter, unfinished)
	} else {
		changed := map[string]any{"updatedAt": map[string]any{"gte": since}}
		filter["or"] = []any{
			unfinished, changed,
			map[string]any{"comments": map[string]any{"some": changed}},
		}
	}
	return c.wholeIssues(ctx, key, filter, false)
}

// IssuesByID returns the issues with these IDs, finished and archived ones
// too. One that Linear no longer has is left out.
func (c Client) IssuesByID(
	ctx context.Context, key string, ids ...string,
) ([]Issue, error) {
	return c.wholeIssues(ctx, key, byID(ids...), true)
}

// byID is the filter for the issues with these IDs.
func byID(ids ...string) map[string]any {
	return map[string]any{"id": map[string]any{"in": ids}}
}

// wholeIssues returns the issues that filter takes, each with its whole lists.
func (c Client) wholeIssues(
	ctx context.Context, key string, filter map[string]any, archived bool,
) ([]Issue, error) {
	all, err := c.issues(
		ctx, key, filter, archived, issuesPerPage, entriesEach,
	)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if !all[i].goesOn() {
			continue
		}
		whole, err := c.wholeIssue(ctx, key, all[i])
		if err != nil {
			return nil, err
		}
		all[i] = whole
	}
	return all, nil
}

// wholeIssue asks for one issue alone with larger limits, and pages its
// comments when more than entriesAlone exist and Linear returned a cursor.
func (c Client) wholeIssue(
	ctx context.Context, key string, issue Issue,
) (Issue, error) {
	again, err := c.issues(
		ctx, key, byID(issue.ID), true, 1, entriesAlone,
	)
	if err != nil {
		return Issue{}, err
	}
	notWhole := errors.New(
		"asking Linear for issues: cannot get all of " + issue.Identifier,
	)
	if len(again) != 1 || again[0].otherListsGoOn() {
		return Issue{}, notWhole
	}
	whole := again[0]
	if !whole.Comments.PageInfo.HasNextPage {
		return whole, nil
	}
	if whole.Comments.PageInfo.EndCursor == "" {
		return Issue{}, notWhole
	}
	comments, err := c.comments(ctx, key, whole.ID)
	if err != nil {
		return Issue{}, err
	}
	whole.Comments = page[Comment]{Nodes: comments}
	return whole, nil
}

// comments returns all comments of the issue with this ID, page after page.
func (c Client) comments(
	ctx context.Context, key, id string,
) ([]Comment, error) {
	return pages[Comment](ctx, c, key, question{
		doing:     "asking Linear for comments",
		query:     commentsQuery,
		variables: map[string]any{"id": id},
	})
}

// issues asks for the issues that filter takes, first at a time, with each
// entries of each of their lists. An issue that is null or has no ID makes the
// answer not whole, which is an error.
func (c Client) issues(
	ctx context.Context, key string, filter map[string]any,
	archived bool, first, each int,
) ([]Issue, error) {
	const doing = "asking Linear for issues"
	all, err := pages[Issue](ctx, c, key, question{
		doing: doing,
		query: issuesQuery,
		variables: map[string]any{
			"filter": filter, "archived": archived,
			"first": first, "each": each,
		},
	})
	// A null is decoded as an issue with nothing in it.
	if slices.ContainsFunc(all, func(i Issue) bool { return i.ID == "" }) {
		return nil, errors.New(doing + ": the answer has an issue without an ID")
	}
	return all, err
}
