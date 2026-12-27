// This file reads the first bracketed issue name from a pull request's title
// and pulls the Acceptance criteria section out of that issue's description.
// No issue or [SPA-0] means an empty list with no Linear lookup; missing,
// duplicated or ambiguous sections stop and ask instead of guessing.

package workflow

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// IssueRefKind tells whether a pull request title links a real Linear issue.
type IssueRefKind string

// Possible issue reference outcomes from ExtractIssueID.
const (
	IssueNone   IssueRefKind = "none"
	IssueLinked IssueRefKind = "linked"
)

// IssueRef is the first bracketed issue reference extracted from a PR title.
type IssueRef struct {
	Kind       IssueRefKind
	Identifier string
}

// CriteriaResult holds the extracted Acceptance criteria section of an issue.
type CriteriaResult struct {
	HasIssue, Unnumbered bool
	Text                 string
	IDs                  []string
}

var (
	issueTitlePattern = regexp.MustCompile(`\[([A-Za-z][A-Za-z0-9]*)-([0-9]+)\]`)
	atxHeadingPattern = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.+?)\s*$`)
	listEntryPattern  = regexp.MustCompile(
		`^(?:[*+-]|[0-9]+[.)])[ \t]+(?:\[[ xX]\][ \t]+)?(.*)$`,
	)
	acTokenPattern = regexp.MustCompile(`(?i)^AC([1-9][0-9]*)(.*)$`)
)

// ExtractIssueID returns the first bracketed issue ID, or IssueNone for SPA-0.
func ExtractIssueID(title string) IssueRef {
	if m := issueTitlePattern.FindStringSubmatch(title); m != nil &&
		strings.Trim(m[2], "0") != "" {
		return IssueRef{IssueLinked, strings.ToUpper(m[1]) + "-" + m[2]}
	}
	return IssueRef{Kind: IssueNone}
}

// EmptyCriteriaFact returns a known empty criteria list for issue-less PRs.
func EmptyCriteriaFact() Fact[CriteriaResult] {
	return Fact[CriteriaResult]{Presence: Known}
}

// ResolveCriteria resolves the PR title's issue ref and extracts its criteria.
func ResolveCriteria(
	title string, linearLook LookHealth, issue LinkedIssueFact,
) (IssueRef, Fact[CriteriaResult], FactsOutcome) {
	ref := ExtractIssueID(title)
	if ref.Kind == IssueNone {
		return ref, EmptyCriteriaFact(), FactsReady
	}
	fact := Fact[CriteriaResult]{
		Presence: Unavailable, Value: CriteriaResult{HasIssue: true},
	}
	if !linearLook.Current {
		fact.Reason = cmp.Or(linearLook.Failure, "waiting for current Linear poll")
		fact.Due = linearLook.Until
		return ref, fact, FactsWait
	}
	if out, stop := checkIssueFact(ref.Identifier, issue, &fact); stop {
		return ref, fact, out
	}
	res, err := ExtractCriteria(issue.Description)
	if err != nil {
		fact.Reason = fmt.Sprintf("linked issue %s: %s", ref.Identifier, err)
		return ref, fact, FactsAsk
	}
	return ref, Fact[CriteriaResult]{Presence: Known, Value: res}, FactsReady
}

func checkIssueFact(
	id string, issue LinkedIssueFact, fact *Fact[CriteriaResult],
) (FactsOutcome, bool) {
	switch {
	case issue.Presence == Absent:
		fact.Presence = Absent
		fact.Reason = "linked issue " + id + " was not found in followed projects"
	case issue.Presence != Known:
		fact.Reason = cmp.Or(issue.Reason, "linked issue "+id+" is unreadable")
		return FactsWait, true
	case issue.Ambiguous:
		fact.Reason = "linked issue " + id +
			" matched multiple issues in followed projects"
	case len(issue.TruncatedLists) > 0:
		fact.Reason = "Linear truncated " +
			strings.Join(issue.TruncatedLists, ", ") + " for " + id
	default:
		return FactsReady, false
	}
	return FactsBlocked, true
}

type sectionSpan struct {
	start, end, level int
	intro             string
}

// ExtractCriteria finds the standalone Acceptance criteria heading or bold
// label outside code fences and extracts its exact text and numbered AC IDs.
func ExtractCriteria(description string) (CriteriaResult, error) {
	lines := strings.Split(strings.ReplaceAll(description, "\r\n", "\n"), "\n")
	spans := findCriteriaSpans(lines)
	if len(spans) == 0 {
		return CriteriaResult{}, errors.New("acceptance criteria section not found")
	}
	if len(spans) > 1 {
		return CriteriaResult{}, errors.New("multiple acceptance criteria sections")
	}
	span := spans[0]
	for span.end > span.start && strings.TrimSpace(lines[span.end-1]) == "" {
		span.end--
	}
	section := lines[span.start:span.end]
	if strings.TrimSpace(span.intro) == "" && len(section) <= 1 {
		return CriteriaResult{}, errors.New("acceptance criteria section is empty")
	}
	ids, err := collectACIDs(section)
	if err != nil {
		return CriteriaResult{}, err
	}
	text := strings.Join(section, "\n")
	return CriteriaResult{true, len(ids) == 0, text, ids}, nil
}

func findCriteriaSpans(lines []string) []sectionSpan {
	var spans []sectionSpan
	fence, inSection, prevBlank := fenceState{}, false, true
	for i, line := range lines {
		if fence.update(line) {
			prevBlank = false
			continue
		}
		if inSection &&
			isSectionEnd(line, spans[len(spans)-1].level, prevBlank) {
			spans[len(spans)-1].end, inSection = i, false
		}
		if level, intro, ok := matchCriteriaStart(line); ok {
			if inSection {
				spans[len(spans)-1].end = i
			}
			spans = append(spans, sectionSpan{i, len(lines), level, intro})
			inSection = true
		}
		prevBlank = strings.TrimSpace(line) == ""
	}
	return spans
}

type fenceState struct {
	char byte
	size int
}

func (f *fenceState) update(line string) bool {
	s := strings.TrimLeft(line, " \t")
	if f.size > 0 {
		if n := len(s) - len(strings.TrimLeft(s, string(f.char))); n >= f.size &&
			strings.TrimSpace(s[n:]) == "" {
			f.char, f.size = 0, 0
		}
		return true
	}
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return false
	}
	n := len(s) - len(strings.TrimLeft(s, string(s[0])))
	if n < 3 || (s[0] == '`' && strings.ContainsRune(s[n:], '`')) {
		return false
	}
	f.char, f.size = s[0], n
	return true
}

func matchCriteriaStart(line string) (int, string, bool) {
	if m := atxHeadingPattern.FindStringSubmatch(line); m != nil {
		title := strings.TrimSpace(strings.TrimRight(m[2], "# \t"))
		if inner, rest, ok := leadingBold(title); ok &&
			strings.TrimSpace(rest) == "" {
			title = inner
		}
		return len(m[1]), "", isCriteriaLabel(title)
	}
	if label, rest, ok := leadingBold(line); ok && isCriteriaLabel(label) {
		return 0, strings.TrimLeft(rest, ":. \t"), true
	}
	return 0, "", false
}

func isCriteriaLabel(s string) bool {
	s = strings.TrimRight(strings.TrimSpace(s), ":.")
	return strings.EqualFold(s, "acceptance criteria")
}

func leadingBold(line string) (string, string, bool) {
	for _, d := range []string{"**", "__"} {
		if strings.HasPrefix(line, d) && !strings.HasPrefix(line, d+d[:1]) {
			if inner, rest, ok := strings.Cut(line[len(d):], d); ok &&
				strings.TrimSpace(inner) != "" {
				return inner, rest, true
			}
		}
	}
	return "", "", false
}

func isSectionEnd(line string, level int, prevBlank bool) bool {
	s := strings.TrimSpace(line)
	for _, mark := range []string{">>>", "+++"} {
		if s == mark || strings.HasPrefix(s, mark+" ") ||
			strings.HasPrefix(s, mark+"\t") {
			return true
		}
	}
	if m := atxHeadingPattern.FindStringSubmatch(line); m != nil {
		return level == 0 || len(m[1]) <= level
	}
	return level == 0 && isPeerBoldLabel(line, prevBlank)
}

func isPeerBoldLabel(line string, prevBlank bool) bool {
	label, rest, ok := leadingBold(line)
	_, isAC := extractACPrefix(label, true)
	if !ok || isAC {
		return false
	}
	tr, tl := strings.TrimSpace(rest), strings.TrimSpace(label)
	return tr == "" || tr == ":" || tr == "." || (prevBlank &&
		(strings.HasSuffix(tl, ":") || strings.HasSuffix(tl, ".") ||
			strings.HasPrefix(tr, ":") || strings.HasPrefix(tr, ".")))
}

func collectACIDs(lines []string) ([]string, error) {
	var ids []string
	seen, fence := map[string]struct{}{}, fenceState{}
	for i, line := range lines {
		if fence.update(line) || i == 0 {
			continue
		}
		if id, ok := parseACEntry(line); ok {
			if _, dup := seen[id]; dup {
				return nil, fmt.Errorf("duplicate acceptance criterion %s", id)
			}
			seen[id], ids = struct{}{}, append(ids, id)
		}
	}
	return ids, nil
}

func parseACEntry(line string) (string, bool) {
	if m := atxHeadingPattern.FindStringSubmatch(line); m != nil {
		return extractACPrefix(m[2], true)
	}
	if label, _, ok := leadingBold(line); ok {
		return extractACPrefix(label, true)
	}
	trimmed := strings.TrimLeft(line, " \t")
	if m := listEntryPattern.FindStringSubmatch(trimmed); m != nil {
		return extractACPrefix(m[1], false)
	}
	return "", false
}

func extractACPrefix(text string, allowSpace bool) (string, bool) {
	if label, _, ok := leadingBold(text); ok {
		text, allowSpace = label, true
	}
	m := acTokenPattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return "", false
	}
	rest := m[2]
	if rest == "" || (allowSpace && (rest[0] == ' ' || rest[0] == '\t')) {
		return "AC" + m[1], true
	}
	if rest = strings.TrimLeft(rest, " \t"); rest == "" ||
		strings.ContainsAny(rest[:1], ":,.)-") ||
		strings.HasPrefix(rest, "—") || strings.HasPrefix(rest, "–") {
		return "AC" + m[1], true
	}
	return "", false
}
