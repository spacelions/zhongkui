package cli

import (
	"cmp"
	"strings"

	"github.com/spacelions/zhongkui/internal/dashboard"
)

// issueScreen is one issue.
type issueScreen struct {
	// Fields are pairs of a name and a value.
	Fields      [][2]string
	Description string
	Comments    []commentScreen
}

// commentScreen is one comment.
type commentScreen struct{ Author, At, Body string }

// issueOf lays out one issue.
func issueOf(one dashboard.Stored) *issueScreen {
	i := one.Issue
	id := line(i.Identifier)
	if one.Left != "" {
		id += " (" + one.Left + ")"
	}
	status := line(i.State.Name)
	if since := at(i.Since()); since != "" {
		status += " since " + since
	}
	s := &issueScreen{
		Fields: [][2]string{
			{"Identifier", id},
			{"Title", line(i.Title)},
			{"Link", line(i.URL)},
			{"Status", status},
			{"Project", value(i.Project.Name)},
			{"Priority", value(i.PriorityLabel)},
			{"Milestone", value(i.ProjectMilestone.Name)},
			{"Blocks", value(strings.Join(i.Blocks(), ", "))},
			{"Blocked by", value(strings.Join(i.BlockedBy(), ", "))},
			{"Pull requests", value(strings.Join(i.PullRequests(), " "))},
		},
		Description: indented(i.Description),
	}
	for _, c := range i.Comments.Nodes {
		s.Comments = append(s.Comments, commentScreen{
			Author: cmp.Or(line(c.Author()), "unknown"),
			At:     at(c.CreatedAt),
			Body:   indented(c.Body),
		})
	}
	return s
}
