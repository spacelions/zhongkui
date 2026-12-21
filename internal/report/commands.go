package report

import "strings"

// Command is a declared command that ran.
type Command struct {
	// Key is the command's key in the settings' [commands] table, such as
	// build. Each security command has the key security.
	Key string
	// Line is the command as declared.
	Line string
	// ExitCode is the code the command exited with.
	ExitCode int
	// Output is what the command wrote to stdout and stderr, in the order
	// it wrote it.
	Output string
}

// Commands returns the declared-commands check's report on failed, the
// commands that failed, in the order given. Its first line says what
// failed. Each command follows on a line of its own, indented by two
// spaces, as its key and its command line, and each line of its output
// follows that, indented by four spaces. Empty lines in the output are
// indented too, so a line that starts further left is always the report's
// own.
func Commands(failed []Command) string {
	var b strings.Builder
	b.WriteString("commands failed:\n")
	for _, c := range failed {
		b.WriteString("  " + c.Key + ": " + c.Line + "\n")
		for line := range strings.Lines(c.Output) {
			b.WriteString("    " + strings.TrimSuffix(line, "\n") + "\n")
		}
	}
	return b.String()
}
