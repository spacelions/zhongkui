package cli

import (
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verify"
)

// newVerify builds zk verify, which runs flow against the base branch and
// prints the report of the checks that failed, or with --json the result
// of the one part it ran.
func newVerify(flow verify.Flow) *cobra.Command {
	var (
		base   string
		only   part
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify the current commit",
		Long: "zk verify reads zk's settings, .zhongkui/config.toml, from the " +
			"base branch's latest commit, never from the working tree or the " +
			"current branch, so a change cannot loosen the settings it is " +
			"judged by. It fails, and lists the files, when the current " +
			"commit changed protected files since it forked from the base " +
			"branch.\n\n" +
			"It also runs the declared build, test and security commands, " +
			"in that order, inside the Nix dev shell (nix develop) and from " +
			"the repository's top directory, on the files in the working " +
			"tree. It fails when one exits with a code other than 0, and " +
			"lists each failed command with its output. When nix cannot " +
			"enter the dev shell, it runs none of them and cannot finish.\n\n" +
			"Last it runs the declared lint command, golangci-lint, the " +
			"same way, but with the base branch's .golangci.yml, and has " +
			"it write its results as JSON. It fails when golangci-lint " +
			"reports any issue, whatever its exit code, and lists each one " +
			"as file:line:column: linter: message, sorted by place. When " +
			"golangci-lint cannot lint, or its results cannot be read, zk " +
			"verify cannot finish.\n\n" +
			"With --only, it runs one part alone: build, lint, test or " +
			"security, the keys under which the settings declare the " +
			"commands. It runs that part's commands as above, and nothing " +
			"for a part with none declared. It skips the protected-files " +
			"check and never looks for where the current commit forked " +
			"from the base branch, so it runs even when the two share no " +
			"commit, as in a shallow clone. Its output and exit code are " +
			"that part's alone.\n\n" +
			"With --json as well, it writes the part's result to standard " +
			"output as JSON, whether the part passed or not, and its report " +
			"to standard error. The JSON names the part, lists the " +
			"commands that ran, as declared and in the order they ran, " +
			"and then lists those that failed, as declared, or for lint " +
			"the findings, each with its rule, file, line, column (0 when " +
			"golangci-lint gave none) and message. When zk verify cannot " +
			"finish, it writes no JSON.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if asJSON && only == "" {
				return errors.New("--json needs --only")
			}
			res, err := flow.Run(cmd.Context(), base, string(only))
			if err != nil {
				return err
			}
			reportTo := cmd.OutOrStdout()
			if asJSON {
				// The exit code still says whether the part passed if this
				// write fails.
				_, _ = io.WriteString(reportTo, res.JSON)
				reportTo = cmd.ErrOrStderr()
			}
			if res.Passed {
				return nil
			}
			// Exit code 1 still says that a check failed if this write fails.
			_, _ = io.WriteString(reportTo, res.Report)
			return ErrChecksFailed
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main",
		"the base branch: its latest commit holds the settings, and changes "+
			"count from where the current commit forked from it. Only a "+
			"branch counts: the local branch of that name, or else the "+
			"remote-tracking branch, never a tag")
	cmd.Flags().Var(&only, "only",
		"run only this part of the checks: "+oneOf(verify.Parts()))
	cmd.Flags().BoolVar(&asJSON, "json", false,
		"with --only, write the part's result to standard output as JSON, "+
			"and the report to standard error")
	return cmd
}

// part is the value of zk verify's --only flag: the part to run alone, or
// "" to run every check. It takes only the names in verify.Parts, so a
// wrong one fails while the flags are parsed, before anything runs.
type part string

// String returns the part's name.
func (p *part) String() string {
	return string(*p)
}

// Set takes name as the part when verify.Parts lists it.
func (p *part) Set(name string) error {
	if !slices.Contains(verify.Parts(), name) {
		return errors.New("must be " + oneOf(verify.Parts()))
	}
	*p = part(name)
	return nil
}

// Type names the flag's value in the help.
func (*part) Type() string {
	return "part"
}

// oneOf lists names, two or more, for people: "a, b or c".
func oneOf(names []string) string {
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " or " + names[last]
}
