// gate.go wires the hidden "zk dashboard gate <policy>" command that an AI
// reviewer's hook runs before each tool call. It stays hidden from normal help
// output and forwards standard input and output to runner.Gate.

package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/runner"
)

// newGate builds the hidden zk dashboard gate command, which evaluates one
// reviewer tool request from stdin against a fixed run policy file and writes
// the JSON hook response to stdout.
func newGate(vendors runner.Vendors, stdin io.Reader) *cobra.Command {
	return &cobra.Command{
		Use:    "gate <policy>",
		Short:  "Evaluate one reviewer tool request",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			err := runner.Gate(
				cmd.Context(), vendors, args[0], stdin, cmd.OutOrStdout(),
			)
			if err != nil {
				return cleaned(err)
			}
			return nil
		},
	}
}
