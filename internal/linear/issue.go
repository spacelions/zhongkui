package linear

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"
)

// Project is a Linear project.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Issue is an issue as Linear answers it. Its JSON form has the field names of
// that answer.
type Issue struct {
	ID            string `json:"id"`
	Identifier    string `json:"identifier"`
	Title         string `json:"title"`
	URL           string `json:"url"`
	Description   string `json:"description"`
	PriorityLabel string `json:"priorityLabel"`
	// ArchivedAt is when the issue was archived or deleted, or "".
	ArchivedAt string `json:"archivedAt"`
	State      struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
	// Project is zero for an issue that is in none.
	Project          Project   `json:"project"`
	ProjectMilestone milestone `json:"projectMilestone"`
	StateHistory     struct {
		Nodes []struct {
			StartedAt time.Time `json:"startedAt"`
		} `json:"nodes"`
	} `json:"stateHistory"`
	Relations        page[relation]   `json:"relations"`
	InverseRelations page[relation]   `json:"inverseRelations"`
	Attachments      page[attachment] `json:"attachments"`
	Comments         page[Comment]    `json:"comments"`
	CreatedAt        time.Time        `json:"createdAt"`
	// AddedToProjectAt is when it last came into its project.
	AddedToProjectAt time.Time `json:"addedToProjectAt"`
	Creator          named     `json:"creator"`
}

// named is something of which zk asks the name only.
type named struct {
	Name string `json:"name"`
}

// milestone is the milestone of an issue's project.
type milestone struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// relation links an issue to another one: RelatedIssue in a relation of the
// issue, and Issue in an inverse one.
type relation struct {
	Type         string     `json:"type"`
	Issue        identified `json:"issue"`
	RelatedIssue identified `json:"relatedIssue"`
}

// identified is another issue, by the ID that people use.
type identified struct {
	Identifier string `json:"identifier"`
}

// attachment is a link on an issue.
type attachment struct {
	URL string `json:"url"`
	ID  string `json:"id"`
}

// Comment is one comment on an issue.
type Comment struct {
	Body         string    `json:"body"`
	CreatedAt    time.Time `json:"createdAt"`
	User         named     `json:"user"`
	BotActor     named     `json:"botActor"`
	ExternalUser named     `json:"externalUser"`
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	// EditedAt is when its author last edited it, or zero.
	EditedAt time.Time `json:"editedAt"`
	// SourceActor is the program that it came through, or nil.
	SourceActor *named `json:"sourceActor"`
}

// Author returns the name of who wrote the comment, or "" when Linear names
// nobody.
func (c Comment) Author() string {
	return cmp.Or(c.User.Name, c.BotActor.Name, c.ExternalUser.Name)
}

// Since returns when the issue got its status, or the zero time when Linear
// did not say.
func (i Issue) Since() time.Time {
	if len(i.StateHistory.Nodes) == 0 {
		return time.Time{}
	}
	return i.StateHistory.Nodes[0].StartedAt
}

// goesOn reports whether one of the issue's lists has more than came.
func (i Issue) goesOn() bool {
	return i.Relations.PageInfo.HasNextPage ||
		i.InverseRelations.PageInfo.HasNextPage ||
		i.Attachments.PageInfo.HasNextPage ||
		i.Comments.PageInfo.HasNextPage
}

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

const issuesQuery = `query($filter: IssueFilter!, $archived: Boolean!,
  $first: Int!, $each: Int!, $after: String) {
  list: issues(filter: $filter, includeArchived: $archived,
    first: $first, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id identifier title url description priorityLabel archivedAt
      state { name type } project { id name } projectMilestone { name id }
      createdAt addedToProjectAt creator { name }
      stateHistory(last: 1) { nodes { startedAt } }
      relations(first: $each) {
        pageInfo { hasNextPage } nodes { type relatedIssue { identifier } }
      }
      inverseRelations(first: $each) {
        pageInfo { hasNextPage } nodes { type issue { identifier } }
      }
      attachments(first: $each) { pageInfo { hasNextPage } nodes { url id } }
      comments(first: $each) {
        pageInfo { hasNextPage }
        nodes {
          body createdAt
          user { name } botActor { name } externalUser { name }
          id url editedAt sourceActor { name }
        }
      }
    }
  }
}`

// The issues of one question, and how many entries of each of an issue's lists
// come with it. An issue whose list goes on is asked for again alone, with
// more. Linear limits how much one question may bring.
const (
	issuesPerPage = 25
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
		again, err := c.issues(
			ctx, key, byID(all[i].ID), true, 1, entriesAlone,
		)
		if err != nil {
			return nil, err
		}
		if len(again) != 1 || again[0].goesOn() {
			return nil, errors.New("asking Linear for issues: cannot get " +
				"all of " + all[i].Identifier)
		}
		all[i] = again[0]
	}
	return all, nil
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
