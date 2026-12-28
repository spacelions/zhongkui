package pullrequest

import (
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/assemble/issue"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
)

func baseInstructionInput() InstructionInput {
	return InstructionInput{
		Role:            assemblepullrequest.StepReview,
		Repository:      "spacelions/zhongkui",
		Reviewer:        "Gemini",
		HeadSHA:         "1111111111111111111111111111111111111111",
		MainSHA:         "2222222222222222222222222222222222222222",
		IssueIdentifier: "SPA-283",
		Path:            assemblepullrequest.ScopeFull,
		Number:          42,
		Round:           2,
		FormVersion:     form.Version,
		Criteria: issue.CriteriaResult{
			HasIssue: true,
			IDs:      []string{"AC1", "AC2"},
		},
		OpenFindings: []form.EarlierRef{{Round: 1, Number: 1}},
		ManualRounds: []int{1, 2},
		Unverified:   []string{"scan rules not configured on main"},
		CheckoutDir:  "/run/checkout",
		MaterialDir:  "/run/material",
		ScratchDir:   "/run/tmp",
		ResultFile:   "/run/result.json",
		Files: map[string]string{
			SheetReview: "Intro above divider\n---\n" +
				"Review #{PR} round {ROUND} by {REVIEWER}.\n" +
				"[Include: scan rules](shared/scan.md)\n",
			"docs/workflow/shared/scan.md": "Nested for {REVIEWER}:\n" +
				"[Include: details](nested/extra.md)\n",
			"docs/workflow/shared/nested/extra.md": "Extra check for #{PR}.\n",
		},
	}
}

func TestExpandInstructionMissingAndExpansion(t *testing.T) {
	in := baseInstructionInput()
	in.Files = map[string]string{}

	// First pass requests the main sheet.
	rendered, missing, err := ExpandInstruction(in)
	if err != nil || rendered != "" ||
		!slices.Equal(missing, []string{SheetReview}) {
		t.Fatalf("missing sheet = (%q, %v, %v)", rendered, missing, err)
	}

	// Provide sheet without its includes -> returns sorted missing includes.
	in.Files[SheetReview] = "Header\r\n---\r\n" +
		"[Include: b](shared/b.md)\r\n[Include: a](shared/a.md)\r\n"
	rendered, missing, err = ExpandInstruction(in)
	wantMissing := []string{
		"docs/workflow/shared/a.md", "docs/workflow/shared/b.md",
	}
	if err != nil || rendered != "" || !slices.Equal(missing, wantMissing) {
		t.Fatalf("missing includes = (%q, %v, %v)", rendered, missing, err)
	}

	// Full primary expansion with nested includes, placeholders, open items,
	// filtered manual rounds, criteria, unverified notes, AGENTS.md, and
	// protected docs.
	full := baseInstructionInput()
	full.Path = assemblepullrequest.ScopeProtectedDocs
	full.HasAgentsFile = true
	rendered, missing, err = ExpandInstruction(full)
	if err != nil || len(missing) != 0 {
		t.Fatalf("full expand = (%v, %v)", missing, err)
	}
	if strings.Contains(rendered, "Intro above divider") {
		t.Fatalf("content above --- was not stripped:\n%s", rendered)
	}
	for _, want := range []string{
		"Review #42 round 2 by Gemini.",
		"Nested for Gemini:",
		"Extra check for #42.",
		"## Service run instructions (form v1)",
		"Only protected documents changed in this pull request.",
		"/run/material/issue.md",
		"/run/material/AGENTS.md",
		"- Round 1, item 1",
		"Earlier manual rounds for this role: round 1.",
		"- `AC1`",
		"- `AC2`",
		"scan rules not configured on main",
		"**Round 2 review (Gemini)**",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered instruction missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "round 2.") {
		t.Errorf("current round leaked into manual rounds:\n%s", rendered)
	}

	// Unnumbered criteria and issue-less variants.
	unnum := baseInstructionInput()
	unnum.Criteria = issue.CriteriaResult{
		HasIssue: true, Unnumbered: true, Text: "- works cleanly",
	}
	unnum.OpenFindings = nil
	unnum.ManualRounds = nil
	unnum.Unverified = nil
	out, _, err := ExpandInstruction(unnum)
	if err != nil || !strings.Contains(out, "- works cleanly") ||
		!strings.Contains(out, "\nNone.\n") {
		t.Fatalf("unnumbered expand = %v\n%s", err, out)
	}

	noIssue := baseInstructionInput()
	noIssue.Criteria = issue.CriteriaResult{}
	out, _, err = ExpandInstruction(noIssue)
	if err != nil || strings.Contains(out, "/run/material/issue.md") ||
		!strings.Contains(out, "No Linear issue is linked") {
		t.Fatalf("no-issue expand = %v\n%s", err, out)
	}

	// Security review role uses SheetSecurityReview and security heading.
	sec := baseInstructionInput()
	sec.Role = assemblepullrequest.StepSecurityReview
	sec.Files = map[string]string{
		SheetSecurityReview: "Top\n---\nSecurity #{PR} round {ROUND} ({REVIEWER})\n",
	}
	out, _, err = ExpandInstruction(sec)
	if err != nil ||
		!strings.Contains(out, "Security #42 round 2 (Gemini)") ||
		!strings.Contains(out, "**Round 2 security review (Gemini)**") ||
		strings.Contains(out, "Acceptance criteria requirements") {
		t.Fatalf("security expand = %v\n%s", err, out)
	}
}

func TestExpandInstructionErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*InstructionInput)
		want   string
	}{
		{
			"unsupported role",
			func(in *InstructionInput) { in.Role = "other" },
			"unsupported review role",
		},
		{
			"unsupported form version",
			func(in *InstructionInput) { in.FormVersion = 99 },
			"unsupported form version",
		},
		{
			"missing repository",
			func(in *InstructionInput) { in.Repository = " " },
			"pull request number, round and reviewer",
		},
		{
			"bad reviewer newline",
			func(in *InstructionInput) { in.Reviewer = "Gemini\nEvil" },
			"pull request number, round and reviewer",
		},
		{
			"missing main SHA",
			func(in *InstructionInput) { in.MainSHA = "" },
			"pinned head and main SHAs",
		},
		{
			"missing result path",
			func(in *InstructionInput) { in.ResultFile = "" },
			"instruction missing result path",
		},
		{
			"missing delimiter",
			func(in *InstructionInput) { in.Files[SheetReview] = "No divider" },
			"has no --- delimiter",
		},
		{
			"empty below delimiter",
			func(in *InstructionInput) { in.Files[SheetReview] = "Top\n---\n  \n" },
			"has no content below ---",
		},
		{
			"malformed include",
			func(in *InstructionInput) {
				in.Files[SheetReview] = "Top\n---\n[Include: broken\n"
			},
			"malformed include directive",
		},
		{
			"absolute include path",
			func(in *InstructionInput) {
				in.Files[SheetReview] = "Top\n---\n[Include: x](/etc/passwd)\n"
			},
			"is outside docs/workflow",
		},
		{
			"escaping relative include path",
			func(in *InstructionInput) {
				in.Files[SheetReview] = "Top\n---\n[Include: x](../../AGENTS.md)\n"
			},
			"escapes docs/workflow",
		},
		{
			"include cycle",
			func(in *InstructionInput) {
				in.Files[SheetReview] = "Top\n---\n[Include: a](shared/a.md)\n"
				in.Files["docs/workflow/shared/a.md"] = "[Include: b](b.md)\n"
				in.Files["docs/workflow/shared/b.md"] = "[Include: a](a.md)\n"
			},
			"include cycle detected",
		},
		{
			"nested include error",
			func(in *InstructionInput) {
				bad := "[Include: bad](bad\\path.md)\n"
				in.Files["docs/workflow/shared/scan.md"] = bad
			},
			"is outside docs/workflow",
		},
		{
			"unresolved placeholder",
			func(in *InstructionInput) {
				in.Files[SheetReview] = "Top\n---\nHello {MYSTERY}\n"
			},
			"unresolved placeholder {MYSTERY}",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInstructionInput()
			tt.mutate(&in)
			_, _, err := ExpandInstruction(in)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ExpandInstruction err = %v, want %q", err, tt.want)
			}
		})
	}
}
