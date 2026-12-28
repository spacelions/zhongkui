// Pure result form specification builder for allocated reviews: turns one
// chosen pull request review slot into a form.Spec, formats the reviewer
// display name, copies earlier open findings, and excludes the current round
// from earlier manual rounds so validation accepts reused round numbers.

package review

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
)

// ReviewerDisplayName formats a configured vendor name for headings and
// instructions (for example, "gemini" becomes "Gemini").
func ReviewerDisplayName(vendor string) string {
	trimmed := strings.TrimSpace(vendor)
	if trimmed == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(trimmed)
	return string(unicode.ToUpper(r)) + trimmed[size:]
}

// BuildFormSpec builds the result form specification for alloc. It excludes
// alloc.Round from ManualRounds so form.ValidateSpec accepts a round that
// shares its number with a manual review, and populates acceptance criteria
// fields only for primary pull request reviews with a linked issue.
func BuildFormSpec(alloc Allocation) form.Spec {
	formName := form.Review
	if alloc.Role == pullrequest.StepSecurityReview {
		formName = form.SecurityReview
	}
	spec := form.Spec{
		Form:        formName,
		Version:     form.Version,
		Reviewer:    ReviewerDisplayName(alloc.Vendor),
		Round:       alloc.Round,
		EarlierOpen: slices.Clone(alloc.Rounds.OpenFindings[alloc.Role]),
		ManualRounds: filterManualRounds(
			alloc.Rounds.ManualRounds[alloc.Role], alloc.Round,
		),
	}
	if formName == form.Review && alloc.Criteria.HasIssue {
		spec.HasIssue = true
		spec.Criteria = slices.Clone(alloc.Criteria.IDs)
		spec.UnnumberedCriteria = alloc.Criteria.Unnumbered
	}
	return spec
}

func filterManualRounds(rounds []int, currentRound int) []int {
	var out []int
	for _, r := range rounds {
		if r >= 1 && r != currentRound && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}
