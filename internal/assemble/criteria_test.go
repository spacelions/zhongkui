package assemble

import (
	"slices"
	"strings"
	"testing"
)

func TestExtractIssueID(t *testing.T) {
	tests := []struct {
		title string
		want  IssueRef
	}{
		{"feat(cli)[SPA-283]: add rules", IssueRef{IssueFound, "SPA-283"}},
		{"[WIP] fix(core)[spa-42]: lowercase", IssueRef{IssueFound, "SPA-42"}},
		{"feat(a)[SPA-10]: also mentions [SPA-20]", IssueRef{IssueFound, "SPA-10"}},
		{"feat(a)[A1-99]: alphanumeric team key", IssueRef{IssueFound, "A1-99"}},
		{"docs(readme)[SPA-0]: no issue", IssueRef{IssueSkip, "SPA-0"}},
		{"docs(readme)[SPA-00]: all zeros", IssueRef{IssueSkip, "SPA-00"}},
		{"docs(readme)[SPA-0]: mentions [SPA-283]", IssueRef{IssueSkip, "SPA-0"}},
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

func TestExtractCriteriaFormatsAndBoundaries(t *testing.T) {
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
	boldCont := "**Acceptance criteria**\n- AC1: ok.\n**Inline** cont\n- AC2: ok."
	got, err = ExtractCriteria(boldCont)
	if err != nil || !slices.Equal(got.IDs, []string{"AC1", "AC2"}) {
		t.Fatalf("bold continuation got = (%+v, %v)", got, err)
	}
}

func TestExtractCriteriaUnnumberedAndErrors(t *testing.T) {
	unnumbered := "## Acceptance criteria\n\n" +
		"- Exits 0 on success.\n- Exits 2 on error.\n"
	got, err := ExtractCriteria(unnumbered)
	if err != nil || !got.Unnumbered || len(got.IDs) != 0 ||
		!strings.Contains(got.Text, "Exits 2 on error.") {
		t.Fatalf("unnumbered = (%+v, %v)", got, err)
	}

	singleLine := "**Acceptance criteria:** Must preserve all logs."
	got, err = ExtractCriteria(singleLine)
	if err != nil || !got.Unnumbered || got.Text != singleLine {
		t.Fatalf("singleLine = (%+v, %v)", got, err)
	}

	inlineTicks := "```code``` not a fence\n## Acceptance criteria\n- AC1: ok."
	got, err = ExtractCriteria(inlineTicks)
	if err != nil || !slices.Equal(got.IDs, []string{"AC1"}) {
		t.Fatalf("inlineTicks = (%+v, %v)", got, err)
	}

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
