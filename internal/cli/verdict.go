package cli

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verdict"
)

// newVerdict builds zk verdict, which runs flow on the commit that --head
// names, with the results in the directory that --results names, if
// given. It prints nothing: the results go to GitHub.
func newVerdict(flow verdict.Flow) *cobra.Command {
	var head, results string
	cmd := &cobra.Command{
		Use:   "verdict",
		Short: "Post the check results on GitHub",
		Long: "zk verdict judges the commit that --head names, as zk verify " +
			"does, and posts the result on it as the \"protected files\" " +
			"check run on GitHub: a failure that lists the protected files " +
			"the commit changed since it forked from origin/main, or a " +
			"success.\n\n" +
			"With --results, it then posts the \"hard checks\" check run " +
			"on the commit too, judged from the results of CI's parallel " +
			"jobs: the files that zk verify --only <part> --json writes, " +
			"one per part, which it reads from that directory and every " +
			"directory below it, taking every file whose name ends in " +
			".json. Each part that origin/main's settings declare must " +
			"have exactly one result, which lists every declared command " +
			"as having run, and no failed command or lint finding. A file " +
			"that holds no result, or a second result for any part, fails " +
			"the check too. Its summary also lists what zk does not verify " +
			"yet. zk verdict judges both before it posts either, and when " +
			"it cannot read the results, it posts nothing.\n\n" +
			"It reads zk's settings from origin/main's latest " +
			"commit. origin/main is a branch, never a tag: the local branch " +
			"of that name, or else the remote-tracking branch. It reads " +
			"commits only: it never checks out the commit " +
			"or reads the working tree, so nothing in the commit runs. CI's " +
			"verdict job runs it with GITHUB_API_URL, GITHUB_REPOSITORY " +
			"and GITHUB_TOKEN set. Once the results are posted, it exits " +
			"0, even when a check failed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("results") && results == "" {
				return errors.New("--results must name a directory")
			}
			return flow.Run(cmd.Context(), head, results)
		},
	}
	cmd.Flags().StringVar(&head, "head", "",
		"the commit to judge, such as a pull request's latest commit")
	// MarkFlagRequired fails only for a flag that does not exist.
	_ = cmd.MarkFlagRequired("head")
	cmd.Flags().StringVar(&results, "results", "",
		"the directory that holds the results of CI's parallel jobs; with "+
			"it, zk verdict also posts the \"hard checks\" check run")
	return cmd
}
