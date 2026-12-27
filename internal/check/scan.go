// scan.go classifies a pull request's changed files into skip, protected
// documents or full review scope, and checks mechanical question scan rules
// against changed paths and case-sensitive added lines.

package check

import (
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/config"
)

// ChangeScope classifies how a pull request's changed files should be reviewed.
type ChangeScope string

const (
	// ScopeSkip skips reviews when all changed paths are unprotected docs.
	ScopeSkip ChangeScope = "skip"
	// ScopeProtectedDocs uses protected-document review instructions alone.
	ScopeProtectedDocs ChangeScope = "protected_documents"
	// ScopeFull uses the full review path.
	ScopeFull ChangeScope = "full"
)

var documentationPatterns = []string{
	"README.md",
	"AGENTS.md",
	"docs/**",
}

// ClassifyChanges classifies changedFiles using main's protected lists.
// Unprotected documentation alone (README.md, AGENTS.md, docs/) returns
// ScopeSkip. Protected documents alone return ScopeProtectedDocs. Any
// protected non-document file or ordinary code file returns ScopeFull.
func ClassifyChanges(
	protected config.Protected, changedFiles []string,
) ChangeScope {
	if len(changedFiles) == 0 {
		return ScopeFull
	}
	if len(Protected(protected, changedFiles)) == 0 {
		if len(MatchingPaths(documentationPatterns, changedFiles)) ==
			len(changedFiles) {
			return ScopeSkip
		}
		return ScopeFull
	}
	if len(MatchingPaths(protected.Files, changedFiles)) > 0 {
		return ScopeFull
	}
	if len(MatchingPaths(protected.Documents, changedFiles)) ==
		len(changedFiles) {
		return ScopeProtectedDocs
	}
	return ScopeFull
}

// MatchesQuestionRule reports whether rule matches changedFiles or addedLines.
func MatchesQuestionRule(
	rule config.Rule, changedFiles, addedLines []string,
) bool {
	_, ok := QuestionRuleMatch(rule, changedFiles, addedLines)
	return ok
}

// QuestionRuleMatch evaluates one mechanical scan rule and returns a plain
// description of the match when it triggers.
func QuestionRuleMatch(
	rule config.Rule, changedFiles, addedLines []string,
) (string, bool) {
	switch rule.Fact {
	case config.FactChangedFiles:
		if hits := MatchingPaths(rule.Matches, changedFiles); len(hits) > 0 {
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
