package report

import "testing"

func TestCommands(t *testing.T) {
	got := Commands([]Command{
		{Key: "build", Line: "go build ./...", ExitCode: 1, Output: "a\n\nb\n"},
		{Key: "security", Line: "exit 2", ExitCode: 2},
		{Key: "security", Line: "printf x", ExitCode: 1, Output: "x"},
	})
	want := "commands failed:\n" +
		"  build: go build ./...\n" +
		"    a\n" +
		"    \n" +
		"    b\n" +
		"  security: exit 2\n" +
		"  security: printf x\n" +
		"    x\n"
	if got != want {
		t.Errorf("Commands = %q, want %q", got, want)
	}
}
