package report

import "strings"

// ProtectedCheckName is the name of the protected-files check run on GitHub.
const ProtectedCheckName = "Protected files"

// CheckRun is the text of a check result that zk posts on GitHub: a title
// of one line, and a summary in Markdown.
type CheckRun struct {
	Title   string
	Summary string
}

// ProtectedCheckRun returns the text of the protected-files check result,
// given paths, the protected files that a change touched. With no paths,
// it says that none changed. Otherwise its summary lists the paths in a
// Markdown code block, one per line, in the order given.
func ProtectedCheckRun(paths []string) CheckRun {
	if len(paths) == 0 {
		return CheckRun{
			Title:   "No protected files changed",
			Summary: "None of the files on the protected lists changed.",
		}
	}
	var b strings.Builder
	b.WriteString("These files on the protected lists changed:\n\n```\n")
	for _, p := range paths {
		b.WriteString(p + "\n")
	}
	b.WriteString("```")
	return CheckRun{Title: "Protected files changed", Summary: b.String()}
}
