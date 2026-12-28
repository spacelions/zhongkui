package issue

import (
	"slices"
	"strings"
	"testing"
)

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
		"* **AC1, when reviews start:** Runs on open pull requests.",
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
