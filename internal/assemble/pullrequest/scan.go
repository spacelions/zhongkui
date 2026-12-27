// scan.go classifies a pull request's changed files into skip, protected
// documents or full review scope, and checks mechanical question scan rules
// against changed paths and case-sensitive added lines.

package pullrequest

import (
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
)

// Scope classifies how a pull request's changed files should be reviewed.
type Scope string

const (
	// ScopeSkip skips reviews when all changed paths are unprotected docs.
	ScopeSkip Scope = "skip"
	// ScopeProtectedDocs uses protected-document review instructions alone.
	ScopeProtectedDocs Scope = "protected_documents"
	// ScopeFull uses the full review path.
	ScopeFull Scope = "full"
)

var documentationPatterns = []string{
	"README.md",
	"AGENTS.md",
	"docs/**",
}

// ClassifyScope classifies changedFiles using main's protected lists.
// Unprotected documentation alone (README.md, AGENTS.md, docs/) returns
// ScopeSkip. Protected documents alone return ScopeProtectedDocs. Any
// protected non-document file or ordinary code file returns ScopeFull.
func ClassifyScope(
	protected config.Protected, changedFiles []string,
) Scope {
	if len(changedFiles) == 0 {
		return ScopeFull
	}
	if len(check.Protected(protected, changedFiles)) == 0 {
		if len(check.MatchingPaths(documentationPatterns, changedFiles)) ==
			len(changedFiles) {
			return ScopeSkip
		}
		return ScopeFull
	}
	if len(check.MatchingPaths(protected.Files, changedFiles)) > 0 {
		return ScopeFull
	}
	if len(check.MatchingPaths(protected.Documents, changedFiles)) ==
		len(changedFiles) {
		return ScopeProtectedDocs
	}
	return ScopeFull
}

// QuestionRuleMatch evaluates one mechanical scan rule and returns a plain
// description of the match when it triggers.
func QuestionRuleMatch(
	rule config.Rule, changedFiles, addedLines []string,
) (string, bool) {
	switch rule.Fact {
	case config.FactChangedFiles:
		if hits := check.MatchingPaths(rule.Matches, changedFiles); len(hits) > 0 {
			return "changed files matched security scan: " +
				strings.Join(hits, ", "), true
		}
	case config.FactAddedLines:
		if hit, ok := firstAddedLineHit(rule.Contains, addedLines); ok {
			return "added lines matched security scan: " + hit, true
		}
	}
	return "", false
}

func firstAddedLineHit(needles, added []string) (string, bool) {
	for _, needle := range needles {
		if slices.ContainsFunc(added, func(line string) bool {
			return strings.Contains(line, needle)
		}) {
			return needle, true
		}
	}
	return "", false
}
