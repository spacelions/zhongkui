package cli

import (
	"context"

	"github.com/spf13/cobra"
)

// newVerify builds zk verify, which hands the base branch to run.
func newVerify(
	run func(ctx context.Context, base string) error,
) *cobra.Command {
	var base string
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify the current commit",
		Long: "zk verify reads zk's settings, .zhongkui/config.toml, from the " +
			"base branch's latest commit, never from the working tree or the " +
			"current branch, so a change cannot loosen the settings it is " +
			"judged by.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return run(cmd.Context(), base)
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main",
		"the base branch, whose latest commit holds the settings")
	return cmd
}
