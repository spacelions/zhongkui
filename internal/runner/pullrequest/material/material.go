// Package material formats pull request, linked Linear issue, changed file
// list and diff evidence into the plain files placed in a review run's private
// material directory. It performs no filesystem I/O and emits no credentials.
package material

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
)

// Input holds the complete non-credential evidence rendered into a run's
// private material directory.
type Input struct {
	PullRequest  github.PullRequest
	MainSHA      string
	Issue        *linear.Issue
	ChangedFiles []string
	DiffPatch    []byte
}

// Render formats pull-request.md, changed-files.txt, diff.patch, and (only
// when a Linear issue is linked) issue.md without truncation or credentials.
func Render(in Input) map[string][]byte {
	files := map[string][]byte{
		"pull-request.md":   []byte(formatPullRequest(in.PullRequest, in.MainSHA)),
		"changed-files.txt": []byte(formatChangedFiles(in.ChangedFiles)),
		"diff.patch":        in.DiffPatch,
	}
	if in.Issue != nil {
		files["issue.md"] = []byte(formatIssue(*in.Issue))
	}
	return files
}

func formatChangedFiles(files []string) string {
	if len(files) == 0 {
		return ""
	}
	return strings.Join(files, "\n") + "\n"
}

func formatPullRequest(pull github.PullRequest, mainSHA string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Pull Request %s#%d\n\n",
		pull.Repository.NameWithOwner, pull.Number)
	fmt.Fprintf(&b, "- Title: %s\n", pull.Title)
	fmt.Fprintf(&b, "- URL: %s\n", pull.URL)
	fmt.Fprintf(&b, "- Author: %s\n", cmp.Or(pull.Author.Login, "unknown"))
	fmt.Fprintf(&b, "- State: %s (draft: %t)\n", pull.State, pull.IsDraft)
	fmt.Fprintf(&b, "- Head commit: %s\n", pull.HeadRefOID)
	fmt.Fprintf(&b, "- Pinned main: %s\n", mainSHA)
	fmt.Fprintf(&b, "- Created: %s\n- Updated: %s\n",
		formatTime(pull.CreatedAt), formatTime(pull.UpdatedAt))
	fmt.Fprintf(&b, "- Changes: +%d -%d across %d files\n",
		pull.Additions, pull.Deletions, pull.ChangedFiles)
	b.WriteString("\n## Description\n\n")
	b.WriteString(pull.Body)
	b.WriteString("\n")
	writePullRequestCommits(&b, pull)
	writePullRequestComments(&b, pull.Comments.Nodes)
	writePullRequestReviews(&b, pull.Reviews.Nodes)
	return b.String()
}

func writePullRequestCommits(b *strings.Builder, pull github.PullRequest) {
	b.WriteString("\n## Head commit and checks\n\n")
	if len(pull.Commits.Nodes) == 0 {
		b.WriteString("None.\n")
		return
	}
	for _, n := range pull.Commits.Nodes {
		c := n.Commit
		author := cmp.Or(c.Author.User.Login, c.Author.Name, "unknown")
		fmt.Fprintf(b, "### Commit %s\n\n", c.OID)
		fmt.Fprintf(b, "- Headline: %s\n- Author: %s\n- Date: %s\n- URL: %s\n",
			c.MessageHeadline, author, formatTime(c.CommittedDate), c.URL)
		writeChecksList(b, c)
	}
}

func writeChecksList(b *strings.Builder, c github.Commit) {
	if c.StatusCheckRollup == nil ||
		len(c.StatusCheckRollup.Contexts.Nodes) == 0 {
		b.WriteString("- Checks: none\n")
		return
	}
	b.WriteString("\n#### Checks\n\n")
	for _, chk := range c.StatusCheckRollup.Contexts.Nodes {
		if chk.Name != "" {
			fmt.Fprintf(b, "- CheckRun %q (app=%s id=%d): status=%s "+
				"conclusion=%s completed=%s url=%s\n",
				chk.Name, chk.CheckSuite.App.Slug,
				chk.CheckSuite.App.DatabaseID, chk.Status, chk.Conclusion,
				formatTime(chk.CompletedAt), chk.Permalink)
		} else {
			fmt.Fprintf(b, "- StatusContext %q: state=%s created=%s url=%s\n",
				chk.Context, chk.State, formatTime(chk.CreatedAt), chk.TargetURL)
		}
	}
}

func writePullRequestComments(b *strings.Builder, comments []github.Comment) {
	b.WriteString("\n## Discussion comments\n\n")
	if len(comments) == 0 {
		b.WriteString("None.\n")
		return
	}
	for _, c := range comments {
		fmt.Fprintf(b, "### Comment by %s at %s (%s)\n\n%s\n\n",
			cmp.Or(c.Author.Login, "unknown"), formatTime(c.CreatedAt),
			c.URL, c.Body)
	}
}

func writePullRequestReviews(b *strings.Builder, reviews []github.Review) {
	b.WriteString("\n## Reviews\n\n")
	if len(reviews) == 0 {
		b.WriteString("None.\n")
		return
	}
	for _, r := range reviews {
		oid := ""
		if r.Commit != nil {
			oid = r.Commit.OID
		}
		fmt.Fprintf(b, "### Review %s by %s (%s, commit %s, at %s, %s)\n\n%s\n\n",
			r.ID, cmp.Or(r.Author.Login, "unknown"), r.State, oid,
			formatTime(r.SubmittedAt), r.URL, r.Body)
		for _, c := range r.Comments.Nodes {
			line := "n/a"
			if c.Line != nil {
				line = strconv.Itoa(*c.Line)
			}
			fmt.Fprintf(b, "#### Inline comment on %s:%s by %s at %s (%s)\n\n%s\n\n",
				c.Path, line, cmp.Or(c.Author.Login, "unknown"),
				formatTime(c.CreatedAt), c.URL, c.Body)
		}
	}
}

func formatIssue(issue linear.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Issue %s: %s\n\n", issue.Identifier, issue.Title)
	fmt.Fprintf(&b, "- URL: %s\n- State: %s (%s)\n- Priority: %s\n",
		issue.URL, issue.State.Name, issue.State.Type, issue.PriorityLabel)
	fmt.Fprintf(&b, "- Project: %s\n- Milestone: %s\n- Creator: %s\n",
		issue.Project.Name, issue.ProjectMilestone.Name, issue.Creator.Name)
	fmt.Fprintf(&b, "- Created: %s\n\n## Description\n\n%s\n",
		formatTime(issue.CreatedAt), issue.Description)
	writeIssueHistory(&b, issue.StateHistory.Nodes)
	writeIssueRelations(&b, issue)
	writeIssueComments(&b, issue.Comments.Nodes)
	return b.String()
}

func writeIssueHistory(b *strings.Builder, nodes []linear.StateChange) {
	b.WriteString("\n## Status history\n\n")
	if len(nodes) == 0 {
		b.WriteString("None.\n")
		return
	}
	ordered := slices.Clone(nodes)
	slices.SortFunc(ordered, func(a, b linear.StateChange) int {
		return a.StartedAt.Compare(b.StartedAt)
	})
	for _, s := range ordered {
		fmt.Fprintf(b, "- %s: %s (%s) ended=%s\n",
			formatTime(s.StartedAt), s.State.Name, s.State.Type,
			formatTime(s.EndedAt))
	}
}

func writeIssueRelations(b *strings.Builder, issue linear.Issue) {
	if len(issue.Relations.Nodes) == 0 &&
		len(issue.InverseRelations.Nodes) == 0 &&
		len(issue.Attachments.Nodes) == 0 {
		return
	}
	b.WriteString("\n## Links and attachments\n\n")
	for _, r := range issue.Relations.Nodes {
		fmt.Fprintf(b, "- Relation %s -> %s\n", r.Type, r.RelatedIssue.Identifier)
	}
	for _, r := range issue.InverseRelations.Nodes {
		fmt.Fprintf(b, "- Inverse relation %s <- %s\n",
			r.Type, r.Issue.Identifier)
	}
	for _, a := range issue.Attachments.Nodes {
		fmt.Fprintf(b, "- Attachment %s: %s\n", a.ID, a.URL)
	}
}

func writeIssueComments(b *strings.Builder, comments []linear.Comment) {
	b.WriteString("\n## Threaded comments\n\n")
	if len(comments) == 0 {
		b.WriteString("None.\n")
		return
	}
	byID := map[string]bool{}
	for _, c := range comments {
		byID[c.ID] = true
	}
	replies := map[string][]linear.Comment{}
	var roots []linear.Comment
	for _, c := range comments {
		if c.Parent != nil && byID[c.Parent.ID] {
			replies[c.Parent.ID] = append(replies[c.Parent.ID], c)
		} else {
			roots = append(roots, c)
		}
	}
	for _, root := range roots {
		writeCommentEntry(b, "###", root)
		for _, rep := range replies[root.ID] {
			writeCommentEntry(b, "#### Reply:", rep)
		}
	}
}

func writeCommentEntry(b *strings.Builder, prefix string, c linear.Comment) {
	edited := ""
	if !c.EditedAt.IsZero() {
		edited = " edited=" + formatTime(c.EditedAt)
	}
	fmt.Fprintf(b, "%s %s at %s%s (%s)\n\n%s\n\n",
		prefix, cmp.Or(c.Author(), "unknown"), formatTime(c.CreatedAt),
		edited, c.URL, c.Body)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
