package cli

import (
	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verdict"
)

// newVerdict builds zk verdict, which runs flow on the commit that --head
// names. It prints nothing: the result goes to GitHub.
func newVerdict(flow verdict.Flow) *cobra.Command {
	var head string
	cmd := &cobra.Command{
		Use:   "verdict",
		Short: "Post the protected-files check result on GitHub",
		Long: "zk verdict judges the commit that --head names, as zk verify " +
			"does, and posts the result on it as the \"Protected files\" " +
			"check run on GitHub: a failure that lists the protected files " +
			"the commit changed since it forked from origin/main, or a " +
			"success. It reads zk's settings from origin/main's latest " +
			"commit. origin/main is a branch, never a tag: the local branch " +
			"of that name, or else the remote-tracking branch. It reads " +
			"commits only: it never checks out the commit " +
			"or reads the working tree, so nothing in the commit runs. CI's " +
			"verdict job runs it with GITHUB_API_URL, GITHUB_REPOSITORY " +
			"and GITHUB_TOKEN set. Once the result is posted, it exits 0, " +
			"even when the check failed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return flow.Run(cmd.Context(), head)
		},
	}
	cmd.Flags().StringVar(&head, "head", "",
		"the commit to judge, such as a pull request's latest commit")
	// What cmd.MarkFlagRequired("head") does, without its error for a flag
	// that does not exist: a wrong name here panics in every test instead.
	cmd.Flags().Lookup("head").Annotations = map[string][]string{
		cobra.BashCompOneRequiredFlag: {"true"},
	}
	return cmd
}
