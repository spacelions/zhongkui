package report

import "testing"

func TestProtected(t *testing.T) {
	got := Protected([]string{"AGENTS.md", "docs/my notes.md"})
	want := "protected files changed:\n  AGENTS.md\n  docs/my notes.md\n"
	if got != want {
		t.Errorf("Protected = %q, want %q", got, want)
	}
}
