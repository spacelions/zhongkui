// Package issue holds zk's readings of an issue as Linear returns it: why it
// is closed, when it got its status, who wrote a comment, and which of its
// lists Linear cut short.
package issue

import (
	"cmp"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// Closed says why i is not an open issue any more, or "".
func Closed(i response.LinearIssue) string {
	switch i.State.Type {
	case "completed", "canceled", "duplicate":
		return "finished"
	}
	if i.ArchivedAt != "" {
		return "archived or deleted"
	}
	return ""
}

// Since returns when i got its newest status, or the zero time when Linear
// did not say.
func Since(i response.LinearIssue) time.Time {
	var newest time.Time
	for _, s := range i.StateHistory.Nodes {
		if s.StartedAt.After(newest) {
			newest = s.StartedAt
		}
	}
	return newest
}

// Author returns the name of who wrote c, or "" when Linear names nobody.
func Author(c response.LinearComment) string {
	return cmp.Or(c.User.Name, c.BotActor.Name, c.ExternalUser.Name)
}

// CutShort names the lists of i that Linear cut short.
func CutShort(i response.LinearIssue) []string {
	var cut []string
	for _, list := range []struct {
		goesOn bool
		name   string
	}{
		{i.StateHistory.PageInfo.HasPreviousPage, "state history"},
		{i.Relations.PageInfo.HasNextPage, "relations"},
		{i.InverseRelations.PageInfo.HasNextPage, "inverse relations"},
		{i.Attachments.PageInfo.HasNextPage, "attachments"},
		{i.Comments.PageInfo.HasNextPage, "comments"},
	} {
		if list.goesOn {
			cut = append(cut, list.name)
		}
	}
	return cut
}
