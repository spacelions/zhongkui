package workflow

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExtractIssueID(t *testing.T) {
	tests := []struct {
		title string
		want  IssueRef
	}{
		{"feat(cli)[SPA-283]: add rules", IssueRef{IssueLinked, "SPA-283"}},
		{"[WIP] fix(core)[spa-42]: lowercase", IssueRef{IssueLinked, "SPA-42"}},
		{"feat(a)[SPA-10]: also mentions [SPA-20]", IssueRef{IssueLinked, "SPA-10"}},
		{"feat(a)[A1-99]: alphanumeric team key", IssueRef{IssueLinked, "A1-99"}},
		{"docs(readme)[SPA-0]: no issue", IssueRef{Kind: IssueNone}},
		{"docs(readme)[SPA-00]: all zeros", IssueRef{Kind: IssueNone}},
		{"docs(readme)[SPA-0]: mentions [SPA-283]", IssueRef{Kind: IssueNone}},
		{"chore: no bracketed identifier at all", IssueRef{Kind: IssueNone}},
		{"[not-an-issue] plain title", IssueRef{Kind: IssueNone}},
	}
	for _, tc := range tests {
		if got := ExtractIssueID(tc.title); got != tc.want {
			t.Errorf("ExtractIssueID(%q) = %+v, want %+v",
				tc.title, got, tc.want)
		}
	}
}

func TestResolveCriteriaPresenceDistinction(t *testing.T) {
	due := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)

	// True empty list on [SPA-0]: Known + HasIssue=false, no Linear lookup.
	ref, fact, out := ResolveCriteria(
		"chore(nix)[SPA-0]: bump",
		LookHealth{Current: false, Failure: "Linear down"},
		LinkedIssueFact{Presence: Absent},
	)
	if ref.Kind != IssueNone || fact.Presence != Known ||
		fact.Value.HasIssue || fact.Value.Text != "" || out != FactsReady {
		t.Fatalf("SPA-0 = (%+v, %+v, %q), want Known empty list",
			ref, fact, out)
	}

	// Linear poll unavailable -> Unavailable (never empty list).
	ref, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		LookHealth{Current: false, Failure: "Linear 500", Until: due},
		LinkedIssueFact{},
	)
	if ref.Identifier != "SPA-283" || fact.Presence != Unavailable ||
		!fact.Value.HasIssue || out != FactsWait || !fact.Due.Equal(due) {
		t.Fatalf("linear fail = (%+v, %+v, %q)", ref, fact, out)
	}

	// Missing named issue -> Absent + FactsBlocked.
	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		LookHealth{Current: true},
		LinkedIssueFact{Presence: Absent},
	)
	if fact.Presence != Absent || out != FactsBlocked ||
		!strings.Contains(fact.Reason, "was not found") {
		t.Fatalf("missing issue = (%+v, %q)", fact, out)
	}

	// Unreadable named issue -> Unavailable + FactsWait.
	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		LookHealth{Current: true},
		LinkedIssueFact{Presence: Unavailable},
	)
	if fact.Presence != Unavailable || out != FactsWait ||
		!strings.Contains(fact.Reason, "is unreadable") {
		t.Fatalf("unreadable issue = (%+v, %q)", fact, out)
	}

	// Ambiguous named issue -> FactsBlocked.
	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		LookHealth{Current: true},
		LinkedIssueFact{Presence: Known, Ambiguous: true},
	)
	if out != FactsBlocked || !strings.Contains(fact.Reason, "multiple issues") {
		t.Fatalf("ambiguous issue = (%+v, %q)", fact, out)
	}

	// Truncated Linear lists -> FactsBlocked.
	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		LookHealth{Current: true},
		LinkedIssueFact{
			Presence:       Known,
			TruncatedLists: []string{"stateHistory"},
		},
	)
	if out != FactsBlocked ||
		!strings.Contains(fact.Reason, "Linear truncated stateHistory") {
		t.Fatalf("truncated issue = (%+v, %q)", fact, out)
	}
}

func TestExtractCriteriaFormatsAndBoundaries(t *testing.T) {
	// Realistic Linear description with page, tech spec sample ACs, code
	// fences, fold markers, bold label and peer bold label boundary.
	desc := strings.Join([]string{
		"### 1. What you type",
		"Sample AC99 in maintainer page must be ignored.",
		"",
		"```markdown",
		"## Acceptance criteria",
		"- AC88: sample inside code fence must be ignored.",
		"```",
		"",
		">>> ## Tech spec",
		"Table mentions AC1 and AC77; not the criteria section.",
		">>>",
		"",
		">>> ## Approved issue",
		">>> Details for agents",
		"",
		"**Acceptance criteria.** Unless one says otherwise, evidence is e2e.",
		"",
		"* **AC1, when reviews start:** Runs on open PRs.",
		"  * Nested detail: AC2 is checked separately.",
		"  ```text",
		"  - **AC50:** code sample inside section ignored for IDs.",
		"  ```",
		"* **AC2, rounds:** Counts once; exact punctuation kept!",
		"",
		"**Not in this issue**",
		"",
		"* Out-of-scope AC999 must not be included.",
		">>>",
	}, "\r\n")

	got, err := ExtractCriteria(desc)
	if err != nil {
		t.Fatalf("ExtractCriteria failed: %v", err)
	}
	wantIDs := []string{"AC1", "AC2"}
	if !got.HasIssue || got.Unnumbered || !slices.Equal(got.IDs, wantIDs) {
		t.Fatalf("got = %+v, want IDs %v", got, wantIDs)
	}
	if !strings.HasPrefix(got.Text, "**Acceptance criteria.** Unless") ||
		!strings.HasSuffix(got.Text, "exact punctuation kept!") ||
		strings.Contains(got.Text, "Not in this issue") ||
		!strings.Contains(got.Text, "AC50") {
		t.Fatalf("unexpected extracted text:\n%s", got.Text)
	}

	// Heading section with child AC headings, numbered list, task bullet,
	// standalone bold AC line, and fold boundary +++.
	headingDesc := strings.Join([]string{
		"## **Acceptance criteria:** ##",
		"",
		"### AC1 Start flow",
		"Starts on pass.",
		"",
		"1. AC2: Handles retries.",
		"- [x] AC3 — Preserves order.",
		"**AC4:** Bold line item.",
		"- AC5",
		"+++ Fold boundary ends section",
		"- AC6: outside fold.",
	}, "\n")
	got, err = ExtractCriteria(headingDesc)
	if err != nil {
		t.Fatalf("heading ExtractCriteria failed: %v", err)
	}
	wantHeadingIDs := []string{"AC1", "AC2", "AC3", "AC4", "AC5"}
	if !slices.Equal(got.IDs, wantHeadingIDs) ||
		strings.Contains(got.Text, "AC6") {
		t.Fatalf("heading got = %+v", got)
	}

	// Heading ends at peer heading and ignores ~~~ code fence.
	peerDesc := strings.Join([]string{
		"## Acceptance criteria",
		"~~~",
		"## Not a boundary inside tilde fence",
		"~~~",
		"- AC10 - First bullet.",
		"- AC10foo not an AC ID.",
		"## Notes",
		"- AC11: outside peer heading.",
	}, "\n")
	got, err = ExtractCriteria(peerDesc)
	if err != nil || !slices.Equal(got.IDs, []string{"AC10"}) ||
		strings.Contains(got.Text, "AC11") {
		t.Fatalf("peer heading got = (%+v, %v)", got, err)
	}

	// Bold section ends at heading or peer bold label with colon after blank.
	boldPeer := "**Acceptance criteria**\n- AC1: ok.\n\n**Areas:** daemon\n"
	got, err = ExtractCriteria(boldPeer)
	if err != nil || !slices.Equal(got.IDs, []string{"AC1"}) ||
		strings.Contains(got.Text, "Areas") {
		t.Fatalf("bold peer got = (%+v, %v)", got, err)
	}
	boldHeadingEnd := "__Acceptance criteria:__\n- AC1: ok.\n### Next\n"
	got, err = ExtractCriteria(boldHeadingEnd)
	if err != nil || !slices.Equal(got.IDs, []string{"AC1"}) ||
		strings.Contains(got.Text, "Next") {
		t.Fatalf("bold heading end got = (%+v, %v)", got, err)
	}
	// Bold line with non-label text (no blank before) stays inside section.
	boldCont := "**Acceptance criteria**\n- AC1: ok.\n**Inline** cont\n- AC2: ok."
	got, err = ExtractCriteria(boldCont)
	if err != nil || !slices.Equal(got.IDs, []string{"AC1", "AC2"}) {
		t.Fatalf("bold continuation got = (%+v, %v)", got, err)
	}
}

func TestExtractCriteriaUnnumberedAndErrors(t *testing.T) {
	// Unnumbered section keeps text and sets Unnumbered=true.
	unnumbered := "## Acceptance criteria\n\n" +
		"- Exits 0 on success.\n- Exits 2 on error.\n"
	got, err := ExtractCriteria(unnumbered)
	if err != nil || !got.Unnumbered || len(got.IDs) != 0 ||
		!strings.Contains(got.Text, "Exits 2 on error.") {
		t.Fatalf("unnumbered = (%+v, %v)", got, err)
	}

	// Single-line bold intro counts as non-empty unnumbered criteria.
	singleLine := "**Acceptance criteria:** Must preserve all logs."
	got, err = ExtractCriteria(singleLine)
	if err != nil || !got.Unnumbered || got.Text != singleLine {
		t.Fatalf("singleLine = (%+v, %v)", got, err)
	}

	// Backtick line with inline backticks is not a code fence.
	inlineTicks := "```code``` not a fence\n## Acceptance criteria\n- AC1: ok."
	got, err = ExtractCriteria(inlineTicks)
	if err != nil || !slices.Equal(got.IDs, []string{"AC1"}) {
		t.Fatalf("inlineTicks = (%+v, %v)", got, err)
	}

	// Error cases: missing, multiple, nested multiple, empty, duplicate IDs.
	errCases := []struct {
		name string
		desc string
		want string
	}{
		{"missing section", "## Summary\nNo criteria here.", "not found"},
		{
			"two sections",
			"## Acceptance criteria\n- AC1: a.\n" +
				"## Notes\n**Acceptance criteria**\n- AC2: b.",
			"multiple",
		},
		{
			"nested second section",
			"## Acceptance criteria\n- AC1: a.\n### Acceptance criteria\n- AC2: b.",
			"multiple",
		},
		{
			"empty heading section",
			"## Acceptance criteria\n\n## Notes\nText.",
			"is empty",
		},
		{
			"empty bold section",
			"**Acceptance criteria**\n\n**Notes**",
			"is empty",
		},
		{
			"duplicate AC ID",
			"## Acceptance criteria\n- AC1: first.\n- **ac1:** dup.",
			"duplicate acceptance criterion AC1",
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ExtractCriteria(tc.desc); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExtractCriteria err = %v, want %q", err, tc.want)
			}
		})
	}
}
