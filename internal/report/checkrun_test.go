package report

import "testing"

func TestProtectedCheckRun(t *testing.T) {
	tests := []struct {
		paths []string
		want  CheckRun
	}{
		{
			nil,
			CheckRun{
				Title:   "No protected files changed",
				Summary: "None of the files on the protected lists changed.",
			},
		},
		{
			[]string{"AGENTS.md"},
			CheckRun{
				Title: "Protected files changed",
				Summary: "These files on the protected lists changed:\n\n" +
					"```\nAGENTS.md\n```",
			},
		},
		// In the order given, not sorted.
		{
			[]string{"docs/my notes.md", ".github/workflows/ci.yml"},
			CheckRun{
				Title: "Protected files changed",
				Summary: "These files on the protected lists changed:\n\n" +
					"```\ndocs/my notes.md\n.github/workflows/ci.yml\n```",
			},
		},
	}
	for _, tt := range tests {
		if got := ProtectedCheckRun(tt.paths); got != tt.want {
			t.Errorf("ProtectedCheckRun(%q) = %q, want %q", tt.paths, got,
				tt.want)
		}
	}
}
