package cli

import (
	"errors"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verify"
)

// verifyHelp is what zk verify --help says about the command.
const verifyHelp = "zk verify reads zk's settings, .zhongkui/config.toml, " +
	"from the base branch's latest commit, never from the working tree or " +
	"the current branch, so a change cannot loosen the settings it is " +
	"judged by. It fails, and lists the files, when the current commit " +
	"changed protected files since it forked from the base branch. When " +
	"the base branch configures a [size] limit, it also counts added lines " +
	"in non-excluded files since that fork and fails, listing the largest " +
	"files, when the total exceeds the limit.\n\n" +
	"[pull_request] max_added_lines, with [product_code] exclude, is the " +
	"new form of [size], and pull-request-lines and --lines-base are the " +
	"new names of the size part and --size-base. A settings file takes one " +
	"form, never both, and a run takes --lines-base or --size-base, not " +
	"both. When the base branch configures a [folder] limit, zk verify also " +
	"counts the Go " +
	"files that [product_code] does not exclude in each folder of the " +
	"current commit, and fails, listing the folders over the limit. --only " +
	"folder-files runs that check alone, without starting Nix or needing a " +
	"merge-base.\n\n" +
	"With --size-base, the [size] count alone starts where the current " +
	"commit forked from that branch or commit instead, as for one pull " +
	"request of a stack counted against its parent. The limit, the " +
	"excluded paths, the git attributes, the lint rules, the commands and " +
	"the protected-files check still come from --base. An unknown or empty " +
	"name stops the run, whatever --only says.\n\n" +
	"It also runs the declared build, test and security commands, in that " +
	"order, inside the Nix dev shell (nix develop) and from the " +
	"repository's top directory, on the files in the working tree. It " +
	"fails when one exits with a code other than 0, and lists each failed " +
	"command with its output. When nix cannot enter the dev shell, it runs " +
	"none of them and cannot finish.\n\n" +
	"Last it runs the declared lint command, golangci-lint, the same way, " +
	"but with the base branch's .golangci.yml, and has it write its " +
	"results as JSON. It fails when golangci-lint reports any issue, " +
	"whatever its exit code, and lists each one as file:line:column: " +
	"linter: message, sorted by place. When golangci-lint cannot lint, or " +
	"its results cannot be read, zk verify cannot finish.\n\n" +
	"With --only, it runs one part alone: build, lint, test, security or " +
	"size. Command parts (build, lint, test and security) run their " +
	"commands as above, and nothing for a part with none declared; they " +
	"skip the protected-files check and both limits and never look for where " +
	"the current commit forked from the base branch, so they run even in a " +
	"shallow clone. The size part runs only the product code size check " +
	"without starting Nix, skips protected files and commands, and needs " +
	"the merge-base with the base branch, or with --size-base's commit. " +
	"Each part's output and exit code are its own."

// newVerify builds zk verify, which runs flow against the base branch and
// prints the report of the checks that failed.
func newVerify(flow verify.Flow) *cobra.Command {
	var (
		base, sizeBase string
		only           part
	)
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify the current commit",
		Long:  verifyHelp,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// A typed empty value is kept, and is not found.
			if !cmd.Flags().Changed("size-base") &&
				!cmd.Flags().Changed("lines-base") {
				sizeBase = base
			}
			report, err := flow.Run(
				cmd.Context(), base, sizeBase, string(only),
			)
			if err != nil {
				return err
			}
			if report == "" {
				return nil
			}
			_, err = io.WriteString(cmd.OutOrStdout(), report)
			if err != nil {
				// Exit code 1 still says that a check failed.
				logger := newLogger(cmd.ErrOrStderr(), false)
				logger.Error("cannot write the report", "error", err)
			}
			return ErrChecksFailed
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main",
		"the base branch: its latest commit holds the settings, and changes "+
			"count from where the current commit forked from it. Only a "+
			"branch counts: the local branch of that name, or else the "+
			"remote-tracking branch, never a tag")
	cmd.Flags().StringVar(&sizeBase, "size-base", "",
		"count the added lines for the [size] limit from where the current "+
			"commit forked from this branch or commit, not from --base. A "+
			"branch of that name, local or else remote-tracking, comes before "+
			"a tag or anything else git takes the name for. When it is not "+
			"given, it is --base")
	cmd.Flags().StringVar(&sizeBase, "lines-base", "",
		"the new name of --size-base, for the [pull_request] limit")
	cmd.MarkFlagsMutuallyExclusive("lines-base", "size-base")
	cmd.Flags().Var(&only, "only",
		"run only this part of the checks: "+oneOf(verify.Parts()))
	return cmd
}

// part is the value of zk verify's --only flag: the part to run alone, or
// "" to run every check. It takes only the names that verify.IsPart accepts,
// so a wrong one fails while the flags are parsed, before anything runs.
type part string

// String returns the part's name.
func (p *part) String() string {
	return string(*p)
}

// Set takes name as the part when verify.IsPart accepts it.
func (p *part) Set(name string) error {
	if !verify.IsPart(name) {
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
