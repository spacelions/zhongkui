// gate.go wires the hidden "zk dashboard gate <policy>" command that agy's
// hook runs before each reviewer tool call. It stays hidden from normal help
// output and forwards standard input and output to daemon.Flow.Gate.

package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/daemon"
)

// newGate builds the hidden zk dashboard gate command, which evaluates one
// reviewer tool request from stdin against a fixed run policy file and writes
// the JSON hook response to stdout.
func newGate(flow daemon.Flow, stdin io.Reader) *cobra.Command {
	return &cobra.Command{
		Use:    "gate <policy>",
		Short:  "Evaluate one reviewer tool request",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			err := flow.Gate(cmd.Context(), args[0], stdin, cmd.OutOrStdout())
			if err != nil {
				return cleaned(err)
			}
			return nil
		},
	}
}
