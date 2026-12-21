package check

import "github.com/spacelions/zhongkui/internal/report"

// Commands is the declared-commands check. It returns the commands in ran
// that failed, those whose exit code is not 0, in the order given. Only
// the exit code counts: a command that prints errors and exits with 0
// passes, and one that prints nothing and exits with another code fails.
func Commands(ran []report.Command) []report.Command {
	var failed []report.Command
	for _, c := range ran {
		if c.ExitCode != 0 {
			failed = append(failed, c)
		}
	}
	return failed
}
