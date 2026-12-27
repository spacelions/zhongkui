// prreceipt.go parses zk receipt markers and viewer-authored manual review
// headings from submitted GitHub pull request reviews, and matches lost
// posting replies back to their stored runs.

package assemble

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spacelions/zhongkui/internal/check"
)

const receiptTagSuffix = "-->"

var (
	manualRoleOrder       = [2]string{StepSecurityReview, StepReview}
	submittedReviewStates = []string{
		"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
	}
)

// SubmittedReview is one GitHub pull request review inspected during round
// and delivery reconciliation.
type SubmittedReview struct {
	ID, Author, State, Body, CommitOID, URL string
	ViewerDidAuthor                         bool
	SubmittedAt                             time.Time
}

// ManualHeading is the parsed opening line of a manually posted PR review.
type ManualHeading struct {
	Role, Reviewer string
	Round          int
}

// ExtractReceiptMarker returns the opaque marker inside a trailing zk receipt
// tag, or "" when no valid receipt tag is present.
func ExtractReceiptMarker(body string) string {
	s := strings.TrimRight(body, " \t\r\n")
	if !strings.HasSuffix(s, receiptTagSuffix) {
		return ""
	}
	end := len(s) - len(receiptTagSuffix)
	idx := strings.LastIndex(s[:end], check.ReceiptMarkerPrefix)
	if idx < 0 {
		return ""
	}
	inner := strings.TrimSpace(s[idx+len(check.ReceiptMarkerPrefix) : end])
	if inner == "" || strings.ContainsAny(inner, " \t\r\n<>") {
		return ""
	}
	return inner
}

// ParseManualHeading recognizes an opening line of the form
// **Round <N> review (<Name>)** or **Round <N> security review (<Name>)**.
func ParseManualHeading(body string) (ManualHeading, bool) {
	first, _, _ := strings.Cut(body, "\n")
	rest, ok := strings.CutPrefix(strings.TrimSuffix(first, "\r"), "**Round ")
	if !ok {
		return ManualHeading{}, false
	}
	rest, ok = strings.CutSuffix(rest, ")**")
	if !ok {
		return ManualHeading{}, false
	}
	numStr, afterNum, ok := strings.Cut(rest, " ")
	if !ok || numStr == "" || numStr[0] < '1' || numStr[0] > '9' {
		return ManualHeading{}, false
	}
	round, err := strconv.Atoi(numStr)
	if err != nil {
		return ManualHeading{}, false
	}
	for _, role := range manualRoleOrder {
		reviewer, matched := strings.CutPrefix(afterNum, role+" (")
		if !matched {
			continue
		}
		if strings.TrimSpace(reviewer) == "" ||
			strings.ContainsAny(reviewer, "()") ||
			strings.ContainsFunc(reviewer, unicode.IsControl) {
			return ManualHeading{}, false
		}
		return ManualHeading{Role: role, Reviewer: reviewer, Round: round}, true
	}
	return ManualHeading{}, false
}

func isSubmittedState(state string) bool {
	return slices.Contains(submittedReviewStates, strings.ToUpper(state))
}

func reconcileReceipts(
	runs []ReviewRun, reviews []SubmittedReview,
) (map[string]string, map[int]bool) {
	reconciled, matched := map[string]string{}, map[int]bool{}
	markers, links := map[string]ReviewRun{}, map[string]bool{}
	for _, run := range runs {
		if run.Marker != "" {
			markers[run.Marker] = run
		}
		links[run.Link] = run.Link != ""
	}
	for i, rev := range reviews {
		if links[rev.URL] {
			matched[i] = true
		}
		if run, ok := matchReceiptRun(rev, markers); ok {
			matched[i] = true
			if run.State == ReviewPosting && rev.ViewerDidAuthor &&
				isSubmittedState(rev.State) {
				reconciled[run.ID] = rev.URL
			}
		}
	}
	return reconciled, matched
}

func matchReceiptRun(
	rev SubmittedReview, markers map[string]ReviewRun,
) (ReviewRun, bool) {
	marker := ExtractReceiptMarker(rev.Body)
	run, exists := markers[marker]
	if marker == "" || !exists ||
		(run.Input.Head != "" && rev.CommitOID != run.Input.Head) {
		return ReviewRun{}, false
	}
	return run, true
}

func collectManualRounds(
	reviews []SubmittedReview, matched map[int]bool,
) (map[string][]int, int, map[int]bool) {
	byRole, counted, highest := map[string][]int{}, map[int]bool{}, 0
	for i, rev := range reviews {
		if matched[i] || !rev.ViewerDidAuthor || !isSubmittedState(rev.State) {
			continue
		}
		h, ok := ParseManualHeading(rev.Body)
		if !ok {
			continue
		}
		counted[h.Round], highest = true, max(highest, h.Round)
		if !slices.Contains(byRole[h.Role], h.Round) {
			byRole[h.Role] = append(byRole[h.Role], h.Round)
		}
	}
	for role := range byRole {
		slices.Sort(byRole[role])
	}
	return byRole, highest, counted
}
