// criteria.go extracts the first bracketed issue identifier from a pull
// request title and resolves its Acceptance criteria through assemble/issue.

package pullrequest

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"

	"github.com/spacelions/zhongkui/internal/assemble"
	"github.com/spacelions/zhongkui/internal/assemble/issue"
)

// IssueRefKind classifies a pull request title's bracketed issue reference.
type IssueRefKind string

// Possible issue reference outcomes from ExtractIssueID.
const (
	IssueNone  IssueRefKind = "none"
	IssueSkip  IssueRefKind = "skip"
	IssueFound IssueRefKind = "found"
)

// IssueRef is the first bracketed issue reference in a pull request title.
type IssueRef struct {
	Kind       IssueRefKind
	Identifier string
}

var issueTitlePattern = regexp.MustCompile(
	`\[([A-Za-z][A-Za-z0-9]*)-([0-9]+)\]`,
)

// ExtractIssueID returns the first bracketed issue ID ([SPA-0] skips).
func ExtractIssueID(title string) IssueRef {
	m := issueTitlePattern.FindStringSubmatch(title)
	if m == nil {
		return IssueRef{Kind: IssueNone}
	}
	id := strings.ToUpper(m[1]) + "-" + m[2]
	if strings.Trim(m[2], "0") == "" {
		return IssueRef{Kind: IssueSkip, Identifier: id}
	}
	return IssueRef{Kind: IssueFound, Identifier: id}
}

// ResolveCriteria resolves the title's issue ref and extracts its criteria.
func ResolveCriteria(
	title string, trackerPoll PollHealth, linked LinkedIssueFact,
) (IssueRef, assemble.Fact[issue.CriteriaResult], FactsOutcome) {
	ref := ExtractIssueID(title)
	if ref.Kind != IssueFound {
		return ref, assemble.Fact[issue.CriteriaResult]{
			Presence: assemble.Known,
		}, FactsReady
	}
	fact := assemble.Fact[issue.CriteriaResult]{
		Presence: assemble.Unavailable,
		Value:    issue.CriteriaResult{HasIssue: true},
	}
	if !trackerPoll.Current {
		fact.Reason = cmp.Or(trackerPoll.Failure,
			"waiting for current "+trackerPoll.Service+" poll")
		fact.Due = trackerPoll.Until
		return ref, fact, FactsWait
	}
	out, stop := checkIssueFact(ref.Identifier, trackerPoll.Service, linked, &fact)
	if stop {
		return ref, fact, out
	}
	res, err := issue.ExtractCriteria(linked.Description)
	if err != nil {
		fact.Reason = fmt.Sprintf("linked issue %s: %s", ref.Identifier, err)
		return ref, fact, FactsAsk
	}
	return ref, assemble.Fact[issue.CriteriaResult]{
		Presence: assemble.Known, Value: res,
	}, FactsReady
}

func checkIssueFact(
	id, tracker string, linked LinkedIssueFact,
	fact *assemble.Fact[issue.CriteriaResult],
) (FactsOutcome, bool) {
	switch {
	case linked.Presence == assemble.Absent:
		fact.Presence = assemble.Absent
		fact.Reason = "linked issue " + id + " was not found in followed projects"
	case linked.Presence != assemble.Known:
		fact.Reason = cmp.Or(linked.Reason, "linked issue "+id+" is unreadable")
		return FactsWait, true
	case linked.Ambiguous:
		fact.Reason = "linked issue " + id +
			" matched multiple issues in followed projects"
	case len(linked.TruncatedLists) > 0:
		fact.Reason = tracker + " truncated " +
			strings.Join(linked.TruncatedLists, ", ") + " for " + id
	default:
		return FactsReady, false
	}
	return FactsBlocked, true
}
