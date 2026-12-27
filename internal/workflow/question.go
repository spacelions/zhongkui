// This file chooses how a pull request is reviewed from the files it changed:
// skip plain documentation, use the protected-document path for protected
// documents alone, or run the full review. It also answers whether a security
// review is needed from scan rules, open security items and the code review.

package workflow

import (
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
)

// ReviewPath selects how sheet 5a reviews a pull request's changed files.
type ReviewPath string

const (
	// PathSkip skips reviews when all changed paths are unprotected docs.
	PathSkip ReviewPath = "skip"
	// PathProtectedDocs uses 5a's protected-document instructions without a
	// feature review.
	PathProtectedDocs ReviewPath = "protected_documents"
	// PathFull uses the full 5a review path.
	PathFull ReviewPath = "full"
)

// PrimarySecuritySignal is the current primary review's answer to whether a
// security review is needed.
type PrimarySecuritySignal string

// Possible answers returned by a primary review for security_review.needed.
const (
	SignalNone   PrimarySecuritySignal = ""
	SignalYes    PrimarySecuritySignal = "yes"
	SignalNo     PrimarySecuritySignal = "no"
	SignalUnsure PrimarySecuritySignal = "unsure"
)

// SecurityQuestionInput holds the facts that answer QuestionSecurityReview.
type SecurityQuestionInput struct {
	Path                ReviewPath
	Rule                *config.Question
	ChangedFiles        []string
	AddedLines          []string
	HasOpenSecurityItem bool
	PrimarySignal       PrimarySecuritySignal
	PrimaryReason       string
}

var documentationPatterns = []string{
	"README.md",
	"AGENTS.md",
	"docs/**",
}

// ChooseReviewPath classifies a pull request's changed paths using main's
// protected lists. Drafts count like any other PR. When all paths are
// unprotected documentation (README.md, AGENTS.md, docs/), reviews are skipped.
// When only protected documents changed, the protected-document path applies.
// Any protected non-document file always takes the full path.
func ChooseReviewPath(protected config.Protected, changed []string) ReviewPath {
	if len(changed) == 0 {
		return PathFull
	}
	if len(check.Protected(protected, changed)) == 0 {
		if len(check.MatchingPaths(documentationPatterns, changed)) ==
			len(changed) {
			return PathSkip
		}
		return PathFull
	}
	if len(check.MatchingPaths(protected.Files, changed)) > 0 {
		return PathFull
	}
	if len(check.MatchingPaths(protected.Documents, changed)) == len(changed) {
		return PathProtectedDocs
	}
	return PathFull
}

// EvaluateSecurityQuestion answers "the security needs a review" as an OR of
// mechanical path/added-line matches (full path only when configured), an
// earlier still-open security finding, or a current primary review answer of
// yes or unsure. A negative primary answer never undoes a mechanical match or
// an open security finding.
func EvaluateSecurityQuestion(in SecurityQuestionInput) Answer {
	if in.Path == PathSkip {
		return Answer{
			Kind:   AnswerNo,
			Reason: "unprotected documentation only",
		}
	}
	var reasons []string
	if in.Path == PathFull && in.Rule != nil {
		reasons = append(reasons, mechanicalSecurityMatches(
			in.Rule, in.ChangedFiles, in.AddedLines,
		)...)
	}
	if in.HasOpenSecurityItem {
		reasons = append(reasons,
			"earlier security review still has an open must-change item",
		)
	}
	if in.PrimarySignal == SignalYes || in.PrimarySignal == SignalUnsure {
		reasons = append(reasons, primarySecurityReason(
			in.PrimarySignal, in.PrimaryReason,
		))
	}
	if len(reasons) > 0 {
		return Answer{
			Kind:   AnswerYes,
			Reason: strings.Join(reasons, "; "),
		}
	}
	if in.PrimarySignal == SignalNo {
		return Answer{
			Kind:   AnswerNo,
			Reason: "no security trigger and review answered no",
		}
	}
	return Answer{
		Kind:   AnswerWait,
		Reason: "waiting for review to answer whether security review is needed",
	}
}

func mechanicalSecurityMatches(
	q *config.Question, changed, added []string,
) []string {
	var reasons []string
	for _, rule := range q.YesIf {
		switch rule.Fact {
		case config.FactChangedFiles:
			if hits := check.MatchingPaths(rule.Matches, changed); len(hits) > 0 {
				reasons = append(reasons,
					"changed files matched security scan: "+
						strings.Join(hits, ", "),
				)
			}
		case config.FactAddedLines:
			if hit, ok := firstAddedLineHit(rule.Contains, added); ok {
				reasons = append(reasons,
					"added lines matched security scan: "+hit,
				)
			}
		}
	}
	return reasons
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

func primarySecurityReason(
	signal PrimarySecuritySignal, why string,
) string {
	if trimmed := strings.TrimSpace(why); trimmed != "" {
		return "review answered " + string(signal) + ": " + trimmed
	}
	return "review answered " + string(signal)
}
