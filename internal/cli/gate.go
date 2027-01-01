// gate.go wires the hidden "zk dashboard gate <policy>" command that an AI
// reviewer's hook runs before each tool call. It stays hidden from normal help
// output and forwards standard input and output to the gate callback.

package cli

import (
	"context"
	"errors"
	"io"

	"github.com/spf13/cobra"
)

// EvaluateGate evaluates one reviewer tool request from stdin against the
// policy file at policyPath and writes the vendor hook response to stdout.
type EvaluateGate func(
	ctx context.Context, policyPath string, stdin io.Reader, stdout io.Writer,
) error

// newGate builds the hidden zk dashboard gate command, which evaluates one
// reviewer tool request from stdin against a fixed run policy file and writes
// the vendor hook response to stdout.
func newGate(gate EvaluateGate, stdin io.Reader) *cobra.Command {
	return &cobra.Command{
		Use:    "gate <policy>",
		Short:  "Evaluate one reviewer tool request",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if gate == nil {
				return errors.New("gate is not configured")
			}
			err := gate(cmd.Context(), args[0], stdin, cmd.OutOrStdout())
			if err != nil {
				return cleaned(err)
			}
			return nil
		},
	}
}
