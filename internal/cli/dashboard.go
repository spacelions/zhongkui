// dashboard.go defines "zk dashboard" and its subcommands (add, remove, stop,
// and the hidden run and gate commands), formats the plain-text dashboard
// view, and cleans untrusted text from the tracker and the forge before
// printing.

package cli

import (
	"context"
	"errors"
	"io"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"text/template"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/daemon"
	"github.com/spacelions/zhongkui/internal/dashboard"
	"github.com/spacelions/zhongkui/internal/runner"
)

// printed is what zk dashboard and zk dashboard add print. Every text in the
// data is cleaned before a template gets it.
var printed = template.Must(template.New("").Parse(
	`{{define "follows"}}{{range .}}zk follows {{.Repository}} ` +
		`with the Linear project {{.Name}}
{{end}}{{end}}` +

		`{{define "dashboard"}}zk's background service runs, version ` +
		`{{.Version}}. It asks Linear every {{.TrackerInterval}} and GitHub ` +
		`every {{.ForgeInterval}}.

{{range .Failures}}{{.Service}} gave no response: {{.Reason}}
{{if .Since}}Its {{.Kind}} below are from {{.Since}}, when it last did.` +
		`{{else}}zk has no {{.Kind}} from it yet.{{end}}

{{end}}{{template "follows" .Following}}{{if .Rows}}
{{range .Rows}}{{.}}
{{end}}{{end}}{{end}}` +

		`{{define "added"}}{{template "follows" .Following}}` +
		`{{if .Linking}}{{.InProject}} of the {{.Linking}} issues that link ` +
		`its pull requests are in that project.
{{end}}{{end}}`,
))

// TODO(SPA-221): once zk dashboard opens the board, this text list is no
// longer what it shows. Keep it as the plain text that zk dashboard prints
// when it does not write to a terminal, with screen, screenOf and the template
// renamed to say so, or remove it. Keep line either way: the board shows the
// same text in a terminal.

// screen is what zk dashboard prints.
type screen struct {
	// Version is that of the background service, and TrackerInterval and
	// ForgeInterval are how often it asks.
	Version                        string
	TrackerInterval, ForgeInterval time.Duration
	// Failures are the services that gave no response the last time.
	Failures  []failureScreen
	Following []dashboard.FollowedRow
	// Rows are the lines of the list, their cells parted by tabs.
	Rows []string
}

// failureScreen is a service that gave no response: why, what zk keeps of
// it, and when it last responded, or "".
type failureScreen struct{ Service, Reason, Kind, Since string }

// newDashboard builds zk dashboard and its commands, which run flow, and, for
// the hidden zk dashboard run, the background service with run.
func newDashboard(
	flow dashboard.Flow, run RunDaemon, gate runner.Gate,
	stdin io.Reader,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dashboard",
		Short: "List every open issue and pull request",
		Long: "zk dashboard lists every open issue of the Linear " +
			"projects that zk follows, the latest status change first, and " +
			"every open pull request of its repositories on GitHub, the latest " +
			"update first.\n\n" +
			"zk's background service asks Linear every 2 minutes and GitHub " +
			"every minute, and writes the responses down in " +
			"Library/Application Support/zk in your home folder. zk dashboard " +
			"starts it when it does not run, and shows what is written down; " +
			"zk dashboard stop stops it. It only reads from Linear and GitHub, " +
			"Linear with the key that zk auth login keeps and GitHub with the " +
			"token that gh has: it does not see LINEAR_API_KEY or " +
			"GITHUB_TOKEN. When one gives no response, zk says why, and shows " +
			"what it knew last. The service logs to " +
			"Library/Logs/zk/service.log.\n\n" +
			"After you install or move gh or zk, type zk dashboard stop and " +
			"then zk dashboard.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			view, err := flow.Show(cmd.Context())
			if err != nil {
				return cleaned(err)
			}
			return show(cmd, "dashboard", screenOf(view))
		},
	}
	cmd.AddCommand(
		newAdd(flow), newRemove(flow), newStop(flow),
		newRun(run), newGate(gate, stdin),
	)
	return cmd
}

// newStop builds zk dashboard stop.
func newStop(flow dashboard.Flow) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the background service",
		Long: "zk dashboard stop stops zk's background service, which stays " +
			"stopped until zk dashboard starts it again.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := flow.Stop(cmd.Context()); err != nil {
				return cleaned(err)
			}
			return say(cmd, "zk's background service is stopped. "+
				"zk dashboard starts it again.")
		},
	}
}

// RunDaemon runs zk's background service until ctx is done, and logs to
// stderr. It is all that zk dashboard run gets of the service: zk dashboard
// and zk dashboard stop start and stop it through zk dashboard's flow.
type RunDaemon func(ctx context.Context, stderr io.Writer) error

// newRun builds zk dashboard run, which launchd runs.
func newRun(run RunDaemon) *cobra.Command {
	return &cobra.Command{
		Use:    "run",
		Short:  "Run the background service",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGTERM)
			defer stop()
			if err := run(ctx, cmd.ErrOrStderr()); err != nil {
				return cleaned(err)
			}
			return nil
		},
	}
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
	s := screen{
		Version:         line(view.Version),
		TrackerInterval: daemon.TrackerInterval,
		ForgeInterval:   daemon.ForgeInterval,
		Following:       cleanedFollowing(view.Following),
	}
	kinds := map[bool]string{false: "issues", true: "pull requests"}
	for _, o := range view.Outages {
		s.Failures = append(s.Failures, failureScreen{
			o.Service, line(o.Failure), kinds[o.Forge], at(o.Responded),
		})
	}
	for _, i := range view.Issues {
		s.Rows = append(s.Rows, strings.Join([]string{
			line(i.Identifier), line(i.Project.Name), line(i.State.Name),
			at(i.Since()), line(i.Title),
		}, "\t"))
	}
	shared := shortNames(view.Following)
	for _, p := range view.PullRequests {
		s.Rows = append(s.Rows, pullRequestRow(p, shared))
	}
	return s
}

// cleanedFollowing returns following with its names cleaned.
func cleanedFollowing(following []dashboard.FollowedRow) []dashboard.FollowedRow {
	clean := make([]dashboard.FollowedRow, 0, len(following))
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

// at returns t in the user's time zone, or "" for the zero time.
func at(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}
