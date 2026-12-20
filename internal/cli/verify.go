package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verify"
)

// newVerify builds zk verify, which runs flow against the base branch and
// prints the report of the checks that failed.
func newVerify(flow verify.Flow) *cobra.Command {
	var base string
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify the current commit",
		Long: "zk verify reads zk's settings, .zhongkui/config.toml, from the " +
			"base branch's latest commit, never from the working tree or the " +
			"current branch, so a change cannot loosen the settings it is " +
			"judged by. It fails, and lists the files, when the current " +
			"commit changed protected files since it forked from the base " +
			"branch.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			report, err := flow.Run(cmd.Context(), base)
			if err != nil {
				return err
			}
			if report == "" {
				return nil
			}
			// Exit code 1 still says that a check failed if this write fails.
			_, _ = io.WriteString(cmd.OutOrStdout(), report)
			return ErrChecksFailed
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main",
		"the base branch: its latest commit holds the settings, and changes "+
			"count from where the current commit forked from it")
	return cmd
}
