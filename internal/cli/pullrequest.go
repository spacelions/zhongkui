package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/dashboard"
)

// pullTemplate prints one pull request, as part of what zk dashboard prints.
const pullTemplate = `{{define "pull"}}{{range .Fields}}` +
	`{{index . 0}}:{{"\t"}}{{index . 1}}
{{end}}
Description:
{{.Description}}

{{.Checks.Heading}}
{{range .Checks.Entries}}    {{.}}
{{end}}
{{.Reviews.Heading}}
{{range .Reviews.Entries}}
Review by {{.Author}}, {{.At}}: {{.State}}
{{with .Body}}{{.}}
{{end}}{{with .Cut}}    Comments on code, {{.}}:
{{end}}{{range .Comments}}    On {{.Path}}, {{.Line}}, by {{.Author}}, {{.At}}:
{{.Body}}
{{end}}{{end}}
{{.Comments.Heading}}
{{range .Comments.Entries}}
Comment by {{.Author}}, {{.At}}:
{{.Body}}
{{end}}{{end}}`

// pullScreen is one pull request.
type pullScreen struct {
	// Fields are pairs of a name and a value.
	Fields      [][2]string
	Description string
	Checks      section[string]
	Reviews     section[reviewScreen]
	Comments    section[commentScreen]
}

// section is a part of a pull request that is a list.
type section[T any] struct {
	Heading string
	Entries []T
}

// reviewScreen is one review.
type reviewScreen struct {
	Author, At, State, Body string
	// Cut says how many of the comments on code came, when not all did.
	Cut      string
	Comments []codeScreen
}

// codeScreen is one comment on a line of code.
type codeScreen struct{ Path, Line, Author, At, Body string }

// cut says how many of total entries came, when not all of them did, or "".
func cut(came, total int) string {
	if total <= came {
		return ""
	}
	return fmt.Sprintf("the newest %d of %d", came, total)
}

// sectionOf is the section name with entries, the heading of which says when
// only came of total are there, or that there is none.
func sectionOf[T any](name string, entries []T, came, total int) section[T] {
	heading := name + ":"
	if some := cut(came, total); some != "" {
		heading = name + ", " + some + ":"
	}
	if len(entries) == 0 {
		heading += " none"
	}
	return section[T]{Heading: heading, Entries: entries}
}

// shortNames returns the names without the owner, in small letters, that
// several of the followed repositories have.
func shortNames(following []dashboard.Followed) map[string]bool {
	owners := map[string]string{}
	shared := map[string]bool{}
	for _, f := range following {
		long := strings.ToLower(f.Repository)
		_, short, _ := strings.Cut(long, "/")
		if other, ok := owners[short]; ok && other != long {
			shared[short] = true
		}
		owners[short] = long
	}
	return shared
}

// pullID returns the ID that people use for p: repository#number, with the
// owner when shared has the repository's name.
func pullID(p dashboard.PullRequest, shared map[string]bool) string {
	name := p.Repository.NameWithOwner
	_, short, _ := strings.Cut(name, "/")
	if !shared[strings.ToLower(short)] {
		name = short
	}
	return line(name) + "#" + strconv.Itoa(p.Number)
}

// pullRow is the line of p in the list, its cells parted by tabs.
func pullRow(p dashboard.PullRequest, shared map[string]bool) string {
	status := "Open"
	if p.IsDraft {
		status = "Draft"
	}
	return strings.Join([]string{
		pullID(p, shared), author(p.Author.Login), status,
		at(p.UpdatedAt), line(p.Title),
	}, "\t")
}

// author returns login as one line, or says that the account is gone.
func author(login string) string {
	return cmp.Or(line(login), "a deleted account")
}

// pullOf lays out one pull request.
func pullOf(
	stored dashboard.StoredPullRequest, shared map[string]bool,
) *pullScreen {
	p := stored.PullRequest
	id := pullID(p, shared)
	switch stored.Left {
	case "":
	case "not followed":
		id += " (not followed)"
	default:
		id += " (finished: " + line(stored.Left) + ")"
	}
	draft := "no"
	if p.IsDraft {
		draft = "yes"
	}
	s := &pullScreen{
		Fields: [][2]string{
			{"Identifier", id},
			{"Repository", line(p.Repository.NameWithOwner)},
			{"Number", strconv.Itoa(p.Number)},
			{"Title", line(p.Title)},
			{"Link", line(p.URL)},
			{"Author", author(p.Author.Login)},
			{"Draft", draft},
			{"Size", fmt.Sprintf("%d lines added, %d removed, %d files "+
				"changed", p.Additions, p.Deletions, p.ChangedFiles)},
			{"Latest commit", value(p.HeadRefOID)},
		},
		Description: indented(p.Body),
		Checks:      checksOf(p),
		Reviews:     reviewsOf(p),
		Comments:    conversationOf(p),
	}
	if stored.Left == "" {
		s.Fields = append(s.Fields, [2]string{"Merging", merging(p)})
	}
	if p.ReviewDecision != "" {
		s.Fields = append(s.Fields,
			[2]string{"Review decision", line(p.ReviewDecision)})
	}
	return s
}

// mergeStates are GitHub's states of a merge that zk puts in its own words.
var mergeStates = map[string]string{
	"BEHIND":    "no, it is behind the base branch",
	"BLOCKED":   "no, the base branch's rules block it",
	"UNSTABLE":  "yes, but a check has not passed",
	"CLEAN":     "yes",
	"HAS_HOOKS": "yes",
}

// merging says whether and how GitHub would let the open p be merged.
func merging(p dashboard.PullRequest) string {
	state := p.MergeStateStatus
	switch {
	case p.IsDraft:
		return "no, it is a draft"
	case p.Mergeable == "CONFLICTING" || state == "DIRTY":
		return "no, it conflicts with the base branch"
	case p.Mergeable == "UNKNOWN" || state == "UNKNOWN":
		return "not known yet, ask again"
	}
	words := cmp.Or(mergeStates[state], value(state))
	if (state == "BEHIND" || state == "BLOCKED") && asAdmin(p) {
		words += "; you can merge it as an admin"
	}
	return words
}

// rulesetsAsked is how many rulesets zk asks GitHub for: when that many come,
// there may be more that zk does not know.
const rulesetsAsked = 5

// asAdmin reports whether the viewer is an admin of p's repository, and may
// pass by every active ruleset on branches as one. GitHub's own field for this
// does not know rulesets.
func asAdmin(p dashboard.PullRequest) bool {
	repository := p.Repository
	rulesets := repository.Rulesets.Nodes
	if repository.ViewerPermission != "ADMIN" ||
		len(rulesets) >= rulesetsAsked {
		return false
	}
	active := 0
	for _, r := range rulesets {
		if r.Enforcement != "ACTIVE" || r.Target != "BRANCH" {
			continue
		}
		var admins bool
		for _, actor := range r.BypassActors.Nodes {
			admins = admins || actor.RepositoryRoleName == "admin"
		}
		if !admins {
			return false
		}
		active++
	}
	return active > 0
}

// checksOf lays out the checks of p's latest commit.
func checksOf(p dashboard.PullRequest) section[string] {
	var rows []string
	for _, c := range dashboard.Checks(p) {
		row := line(c.Name) + "\t" + line(c.Result)
		if when := at(c.At); when != "" {
			row += "\t" + when
		}
		rows = append(rows, row)
	}
	all := p.Checks()
	return sectionOf("Checks", rows, len(all.Nodes), all.TotalCount)
}

// newestFirst returns a copy of entries, the latest of when first.
func newestFirst[T any](entries []T, when func(T) time.Time) []T {
	sorted := slices.Clone(entries)
	slices.SortStableFunc(sorted, func(a, b T) int {
		return when(b).Compare(when(a))
	})
	return sorted
}

// written is when c was written.
func written(c dashboard.Comment) time.Time { return c.CreatedAt }

// reviewsOf lays out p's reviews, each with its comments on code.
func reviewsOf(p dashboard.PullRequest) section[reviewScreen] {
	var reviews []reviewScreen
	for _, r := range newestFirst(p.Reviews.Nodes,
		func(r dashboard.Review) time.Time { return r.SubmittedAt }) {
		review := reviewScreen{
			Author: author(r.Author.Login), At: at(r.SubmittedAt),
			State: line(r.State),
			Cut:   cut(len(r.Comments.Nodes), r.Comments.TotalCount),
		}
		if r.Body != "" {
			review.Body = indented(r.Body)
		}
		for _, c := range newestFirst(r.Comments.Nodes, written) {
			where := "a line that has changed since"
			if c.Line != nil {
				where = "line " + strconv.Itoa(*c.Line)
			}
			review.Comments = append(review.Comments, codeScreen{
				Path: line(c.Path), Line: where,
				Author: author(c.Author.Login), At: at(c.CreatedAt),
				Body: indented(indented(c.Body)),
			})
		}
		reviews = append(reviews, review)
	}
	return sectionOf("Reviews", reviews,
		len(p.Reviews.Nodes), p.Reviews.TotalCount)
}

// conversationOf lays out p's comments that are not on code.
func conversationOf(p dashboard.PullRequest) section[commentScreen] {
	var comments []commentScreen
	for _, c := range newestFirst(p.Comments.Nodes, written) {
		comments = append(comments, commentScreen{
			Author: author(c.Author.Login), At: at(c.CreatedAt),
			Body: indented(c.Body),
		})
	}
	return sectionOf("Comments", comments,
		len(p.Comments.Nodes), p.Comments.TotalCount)
}
