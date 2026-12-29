package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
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
	"the base branch configures a [pull_request] limit, it also counts the " +
	"lines added since that fork in the files that [product_code] does not " +
	"exclude, and fails, listing the largest files, when the total exceeds " +
	"the limit. When the base branch configures a [folder] limit, it also " +
	"counts the Go files that [product_code] does not exclude in each folder " +
	"of the current commit, and fails, listing the folders over the limit.\n\n" +
	"With --lines-base, the [pull_request] count alone starts where the " +
	"current commit forked from that branch or commit instead, as for one " +
	"pull request of a stack counted against its parent. The limit, the " +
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
	"With --only, it runs one part alone: build, lint, test, security, " +
	"pull-request-lines, folder-files or coverage. Command parts (build, " +
	"lint, test and security) run their commands as above, and nothing for a " +
	"part with none declared; they skip the protected-files check and both " +
	"limits and never look for where the current commit forked from the base " +
	"branch, so they run even in a shallow clone. The pull-request-lines " +
	"part runs only the pull request line check without starting Nix, skips " +
	"protected files and commands, and needs the merge-base with the base " +
	"branch, or with --lines-base's commit. The folder-files part runs only " +
	"the folder limit check, without starting Nix or needing a merge-base. " +
	"Each part's output and exit code are its own.\n\n" +
	"With --only coverage, it judges coverage data that the tests already " +
	"wrote: the Go coverage profiles that --coverage-data names. It runs no " +
	"test, no command and no Nix. The thresholds and the folders left out " +
	"come from [coverage] on the base branch. It prints every group with its " +
	"covered statements, its percentage and its threshold, and fails when " +
	"one is too low. Without --only, zk verify leaves coverage out until M4, " +
	"when zk runs the tests with coverage itself, so a pass there says " +
	"nothing about coverage."

// newVerify builds zk verify, which runs flow against the base branch and
// prints its report.
func newVerify(flow verify.Flow) *cobra.Command {
	var (
		base, linesBase string
		only            part
		coverageData    []string
	)
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify the current commit",
		Long:  verifyHelp,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Without data there is nothing to judge, and data that no part
			// judges could be taken for a coverage check.
			if cmd.Flags().Changed("coverage-data") !=
				(only == verify.CoveragePart) {
				return errors.New("--only coverage and --coverage-data go " +
					"together: give both or neither")
			}
			// A typed empty value is kept, and is not found.
			if !cmd.Flags().Changed("lines-base") {
				linesBase = base
			}
			result, err := flow.Run(cmd.Context(), verify.Options{
				Base: base, LinesBase: linesBase, Part: string(only),
				CoverageData: coverageData,
			})
			if err != nil {
				return err
			}
			return printResult(cmd, result)
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main",
		"the base branch: its latest commit holds the settings, and changes "+
			"count from where the current commit forked from it. Only a "+
			"branch counts: the local branch of that name, or else the "+
			"remote-tracking branch, never a tag")
	cmd.Flags().StringVar(&linesBase, "lines-base", "",
		"count the added lines for the [pull_request] limit from where the "+
			"current commit forked from this branch or commit, not from "+
			"--base. A branch of that name, local or else remote-tracking, "+
			"comes before a tag or anything else git takes the name for. When "+
			"it is not given, it is --base")
	cmd.Flags().Var(&only, "only",
		"run only this part of the checks: "+oneOf(verify.Parts()))
	// A file's name may hold a comma, so no value is split.
	cmd.Flags().StringArrayVar(&coverageData, "coverage-data", nil,
		"with --only coverage, judge the Go coverage profile in this `FILE`; "+
			"may be given more than once")
	return cmd
}

// printResult writes the report in result, and returns ErrChecksFailed when a
// check failed.
func printResult(cmd *cobra.Command, result verify.Result) error {
	var err error
	if result.Report != "" {
		_, err = io.WriteString(cmd.OutOrStdout(), result.Report)
	}
	if !result.Failed {
		if err != nil {
			// What passed reached nobody, so the run does not pass.
			return fmt.Errorf("cannot write the report: %w", err)
		}
		return nil
	}
	if err != nil {
		// Exit code 1 still says that a check failed.
		logger := newLogger(cmd.ErrOrStderr(), false)
		logger.Error("cannot write the report", "error", err)
	}
	return ErrChecksFailed
}

// part is the value of zk verify's --only flag: the part to run alone, or
// "" to run every check. It takes only the names in verify.Parts, so a wrong
// one fails while the flags are parsed, before anything runs.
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
