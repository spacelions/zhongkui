package cli

import (
	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verify"
)

// newVerify builds zk verify, which runs flow against the base branch.
func newVerify(flow verify.Flow) *cobra.Command {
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
			return flow.Run(cmd.Context(), base)
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main",
		"the base branch, whose latest commit holds the settings")
	return cmd
}
