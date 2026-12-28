// Package material formats pull request, linked Linear issue, changed file
// list, diff and pinned main AGENTS.md evidence into the plain files placed in
// a review run's private material directory. It uses embedded .tmpl templates,
// quotes untrusted body lines so they cannot forge headings, performs no
// filesystem I/O, and emits no credentials.
package material

import (
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
)

var (
	//go:embed pull-request.md.tmpl
	pullRequestTemplateText string
	//go:embed issue.md.tmpl
	issueTemplateText string

	templateFuncs = template.FuncMap{
		"formatTime":   formatTime,
		"quote":        quote,
		"safePath":     safePath,
		"commitAuthor": commitAuthor,
		"reviewCommit": reviewCommit,
		"lineNumber":   lineNumber,
		"editedTag":    editedTag,
	}
	pullRequestTmpl = template.Must(
		template.New("pull-request.md.tmpl").Funcs(templateFuncs).
			Parse(pullRequestTemplateText),
	)
	issueTmpl = template.Must(
		template.New("issue.md.tmpl").Funcs(templateFuncs).
			Parse(issueTemplateText),
	)
)

// Input holds the complete non-credential evidence rendered into a run's
// private material directory.
type Input struct {
	PullRequest  github.PullRequest
	MainSHA      string
	Issue        *linear.Issue
	ChangedFiles []string
	DiffPatch    []byte
	AgentsMD     []byte
}

type pullRequestView struct {
	PullRequest github.PullRequest
	MainSHA     string
}

type issueThread struct {
	Root    linear.Comment
	Replies []linear.Comment
}

type issueView struct {
	Issue    linear.Issue
	History  []linear.StateChange
	HasLinks bool
	Threads  []issueThread
}

// Render formats pull-request.md, changed-files.txt, diff.patch, and (when
// present) issue.md and pinned AGENTS.md without truncation or credentials.
func Render(in Input) (map[string][]byte, error) {
	pullBytes, pullErr := executeTemplate(pullRequestTmpl, pullRequestView{
		PullRequest: in.PullRequest, MainSHA: in.MainSHA,
	})
	files := map[string][]byte{
		"pull-request.md":   pullBytes,
		"changed-files.txt": []byte(formatChangedFiles(in.ChangedFiles)),
		"diff.patch":        in.DiffPatch,
	}
	var issueErr error
	if in.Issue != nil {
		var issueBytes []byte
		issueBytes, issueErr = executeTemplate(
			issueTmpl, buildIssueView(*in.Issue),
		)
		files["issue.md"] = issueBytes
	}
	if len(in.AgentsMD) > 0 {
		files["AGENTS.md"] = in.AgentsMD
	}
	return files, errors.Join(pullErr, issueErr)
}

func executeTemplate(t *template.Template, data any) ([]byte, error) {
	var buf bytes.Buffer
	err := t.Execute(&buf, data)
	return buf.Bytes(), err
}

func buildIssueView(issue linear.Issue) issueView {
	history := slices.Clone(issue.StateHistory.Nodes)
	slices.SortFunc(history, func(a, b linear.StateChange) int {
		return a.StartedAt.Compare(b.StartedAt)
	})
	return issueView{
		Issue:   issue,
		History: history,
		HasLinks: len(issue.Relations.Nodes) > 0 ||
			len(issue.InverseRelations.Nodes) > 0 ||
			len(issue.Attachments.Nodes) > 0,
		Threads: buildThreads(issue.Comments.Nodes),
	}
}

func buildThreads(comments []linear.Comment) []issueThread {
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
	threads := make([]issueThread, 0, len(roots))
	for _, root := range roots {
		threads = append(threads, issueThread{
			Root: root, Replies: replies[root.ID],
		})
	}
	return threads
}

func formatChangedFiles(files []string) string {
	if len(files) == 0 {
		return ""
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = safePath(f)
	}
	return strings.Join(out, "\n") + "\n"
}

func safePath(p string) string {
	if strings.ContainsAny(p, "\r\n") {
		return strconv.Quote(p)
	}
	return p
}

func quote(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n")
}

func commitAuthor(c github.Commit) string {
	return cmp.Or(c.Author.User.Login, c.Author.Name, "unknown")
}

func reviewCommit(r github.Review) string {
	if r.Commit != nil {
		return r.Commit.OID
	}
	return ""
}

func lineNumber(line *int) string {
	if line != nil {
		return strconv.Itoa(*line)
	}
	return "n/a"
}

func editedTag(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return " edited=" + formatTime(t)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
