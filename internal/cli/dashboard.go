package cli

import (
	"cmp"
	"errors"
	"strings"
	"text/tabwriter"
	"text/template"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/dashboard"
)

// printed is what zk dashboard and zk dashboard add print. Every text in the
// data is cleaned before a template gets it.
var printed = template.Must(template.New("").Parse(
	`{{define "follows"}}{{range .}}zk follows {{.Repository}} ` +
		`with the Linear project {{.Name}}
{{end}}{{end}}` +

		`{{define "dashboard"}}{{with .Reason}}Linear gave no answer: {{.}}
What follows is from {{$.Since}}, when it last did.

{{end}}{{with .Issue}}{{range .Fields}}{{index . 0}}:{{"\t"}}{{index . 1}}
{{end}}
Description:
{{.Description}}
{{range .Comments}}
Comment by {{.Author}}, {{.At}}:
{{.Body}}
{{end}}{{else}}{{template "follows" .Following}}{{if not .Following}}` +
		`zk follows nothing yet. Type zk dashboard add in a repository's ` +
		`folder, or name the folder after it.
{{end}}{{if .Rows}}
{{range .Rows}}{{.}}
{{end}}{{end}}{{end}}{{end}}` +

		`{{define "added"}}{{template "follows" .Following}}` +
		`{{if .Linking}}{{.InProject}} of the {{.Linking}} issues that link ` +
		`its pull requests are in that project.
{{end}}{{end}}`,
))

// TODO(SPA-221): once zk dashboard opens the board, this text list is no
// longer what it shows. Keep it as the plain text that zk dashboard prints
// when it does not write to a terminal, renamed to say so (printout,
// newPrintout, issuePrintout), or remove it. Keep line and indented either
// way: the board shows the same text in a terminal.

// screen is what zk dashboard prints.
type screen struct {
	// Reason is why Linear gave no answer, or "", and Since when it last did.
	Reason, Since string
	Following     []dashboard.Followed
	// Rows are the lines of the list, their cells parted by tabs.
	Rows []string
	// Issue is the one that was asked for, or nil for the list.
	Issue *issueScreen
}

// issueScreen is one issue.
type issueScreen struct {
	// Fields are pairs of a name and a value.
	Fields      [][2]string
	Description string
	Comments    []commentScreen
}

// commentScreen is one comment.
type commentScreen struct{ Author, At, Body string }

// newDashboard builds zk dashboard and its commands, which run flow.
func newDashboard(flow dashboard.Flow) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dashboard [issue]",
		Short: "List every open issue",
		Long: "zk dashboard lists every open issue of the Linear " +
			"projects that zk follows, the latest status change first. With an " +
			"issue's ID, such as SPA-7, it shows all that zk has on that " +
			"issue.\n\n" +
			"zk asks Linear when you type the command, with the key that zk " +
			"auth keeps, or the one in LINEAR_API_KEY, and writes the answers " +
			"down in Library/Application Support/zk in your home folder. When " +
			"Linear gives no answer, zk says why, and shows what it knew last.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var id string
			if len(args) > 0 {
				id = args[0]
			}
			view, err := flow.Look(cmd.Context(), id)
			if err != nil {
				return cleaned(err)
			}
			return show(cmd, "dashboard", screenOf(view))
		},
	}
	cmd.AddCommand(newAdd(flow), newRemove(flow))
	return cmd
}

// newAdd builds zk dashboard add.
func newAdd(flow dashboard.Flow) *cobra.Command {
	var projects []string
	cmd := &cobra.Command{
		Use:   "add [folder]",
		Short: "Follow the repository of a folder",
		Long: "zk dashboard add makes zk follow the repository on GitHub of " +
			"the current folder, or of the folder named after it, together " +
			"with its Linear project: the one that most of the issues are in " +
			"that link a pull request of the repository. Typed again, it " +
			"replaces the repository's projects.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			added, err := flow.Add(cmd.Context(), folder(args), projects)
			if err != nil {
				return cleaned(err)
			}
			added.Following = cleanedFollowing(added.Following)
			return show(cmd, "added", added)
		},
	}
	// A project's name may hold a comma, so no value is split.
	cmd.Flags().StringArrayVar(&projects, "project", nil,
		"a Linear project to follow, in place of the one zk finds; "+
			"may be given more than once")
	return cmd
}

// newRemove builds zk dashboard remove.
func newRemove(flow dashboard.Flow) *cobra.Command {
	return &cobra.Command{
		Use:   "remove [folder]",
		Short: "Stop following the repository of a folder",
		Long: "zk dashboard remove ends following the repository of the " +
			"current folder, or of the folder named after it. What zk has " +
			"on its issues stays.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			repository, err := flow.Remove(cmd.Context(), folder(args))
			if err != nil {
				return cleaned(err)
			}
			return say(cmd, "zk does not follow "+repository+" now.")
		},
	}
}

// folder is the folder that args name, or the current one.
func folder(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return "."
}

// show writes the template name, filled with data, to standard output, with
// its tab-parted cells in columns.
func show(cmd *cobra.Command, name string, data any) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	err := printed.ExecuteTemplate(w, name, data)
	return errors.Join(err, w.Flush())
}

// screenOf lays out view.
func screenOf(view dashboard.View) screen {
	s := screen{Following: cleanedFollowing(view.Following)}
	if view.Failure != nil {
		s.Reason = line(view.Failure.Error())
		s.Since = at(view.Linear.Answered)
	}
	for _, i := range view.Issues {
		s.Rows = append(s.Rows, strings.Join([]string{
			line(i.Identifier), line(i.Project.Name), line(i.State.Name),
			at(i.Since()), line(i.Title),
		}, "\t"))
	}
	if view.One != nil {
		s.Issue = issueOf(*view.One)
	}
	return s
}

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

// cleanedFollowing returns following with its names cleaned.
func cleanedFollowing(following []dashboard.Followed) []dashboard.Followed {
	clean := make([]dashboard.Followed, 0, len(following))
	for _, f := range following {
		f.Repository, f.Name = line(f.Repository), line(f.Name)
		clean = append(clean, f)
	}
	return clean
}

// cleaned returns err with what others wrote in it cleaned. Its message is one
// line, but for the list of projects, which has one for each.
func cleaned(err error) error {
	refused, ok := errors.AsType[*dashboard.ProjectError](err)
	if !ok {
		return errors.New(line(err.Error()))
	}
	names := make([]string, 0, len(refused.Projects))
	for _, name := range refused.Projects {
		names = append(names, line(name))
	}
	return &dashboard.ProjectError{
		Reason: line(refused.Reason), Projects: names,
	}
}

// block returns text without the control and format characters, which can
// steer a terminal, but for the line ends; a tab becomes a space, so it makes
// no column.
func block(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r != '\n' && (unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)):
			return -1
		}
		return r
	}, text)
}

// line returns block's text as one line, so it cannot pass for a line of zk's
// own.
func line(text string) string {
	return strings.ReplaceAll(block(text), "\n", " ")
}

// indented returns block's text with every line indented, so none can pass
// for a line of zk's own.
func indented(text string) string {
	text = strings.TrimRight(block(text), "\n")
	return "    " + strings.ReplaceAll(text, "\n", "\n    ")
}

// value returns text as one line, or "none" when there is none.
func value(text string) string {
	return cmp.Or(line(text), "none")
}

// at returns t in the user's time zone, or "" for the zero time.
func at(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}
