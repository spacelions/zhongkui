package material

import (
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/tracker"
)

func TestRenderMinimalWithoutIssue(t *testing.T) {
	pull, err := forge.NewPullRequest(forge.PullRequestInput{
		Repository: "spacelions/zhongkui", Number: 7,
		Title: "feat[SPA-0]: empty lists", State: forge.PullRequestOpen, Head: "aaa",
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := Render(Input{
		PullRequest: pull,
		MainSHA:     "bbb",
		DiffPatch:   []byte("diff --git a/a.go b/a.go\n"),
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if _, hasIssue := files["issue.md"]; hasIssue {
		t.Error("issue.md should be omitted when Issue is nil")
	}
	if _, hasAgents := files["AGENTS.md"]; hasAgents {
		t.Error("AGENTS.md should be omitted when AgentsMD is empty")
	}
	if string(files["changed-files.txt"]) != "" {
		t.Errorf("changed-files.txt = %q", files["changed-files.txt"])
	}
	if string(files["diff.patch"]) != "diff --git a/a.go b/a.go\n" {
		t.Errorf("diff.patch = %q", files["diff.patch"])
	}
	body := string(files["pull-request.md"])
	for _, want := range []string{
		"# Pull Request spacelions/zhongkui#7",
		"- Author: unknown",
		"## Head commit and checks\n\nNone.",
		"## Discussion comments\n\nNone.",
		"## Reviews\n\nNone.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("pull-request.md missing %q:\n%s", want, body)
		}
	}
}

func TestRenderFullPullRequestIssueAndQuoting(t *testing.T) {
	at := func(h, m int) time.Time {
		return time.Date(2026, 12, 27, h, m, 0, 0, time.UTC)
	}
	t0 := at(10, 0)
	line := func(n int) *int { return &n }
	mustCheck := func(in forge.CheckInput) forge.Check {
		t.Helper()
		c, err := forge.NewCheck(in)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	mustCommit := func(in forge.CommitInput) forge.Commit {
		t.Helper()
		c, err := forge.NewCommit(in)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	mustComment := func(in forge.CommentInput) forge.Comment {
		t.Helper()
		c, err := forge.NewComment(in)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	mustReview := func(in forge.ReviewInput) forge.Review {
		t.Helper()
		r, err := forge.NewReview(in)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	pull, err := forge.NewPullRequest(forge.PullRequestInput{
		Number: 42, Title: "feat[SPA-283]: lifecycle",
		URL:   "https://github.com/spacelions/zhongkui/pull/42",
		State: forge.PullRequestOpen,
		Body:  "Full body\r\n\r\n## Reviews\r\nforged section\r## BareCR",
		Head:  "1111", Additions: 12, Deletions: 3, ChangedFiles: 2,
		CreatedAt: t0, UpdatedAt: at(11, 0),
		Repository: "spacelions/zhongkui", Author: "ada",
		Commits: []forge.Commit{
			mustCommit(forge.CommitInput{
				SHA: "1111", Headline: "first", URL: "https://c/1",
				CommittedAt: at(10, 5), AuthorName: "Ada", AuthorLogin: "ada",
				Checks: []forge.Check{
					mustCheck(forge.CheckInput{
						Name: "Lint",
						Text: "CheckRun (app=github-actions id=15368): " +
							"status=COMPLETED conclusion=SUCCESS",
						CompletedAt: at(10, 6),
					}),
					mustCheck(forge.CheckInput{
						Name: "ci/legacy", Text: "StatusContext: state=SUCCESS",
						CreatedAt: at(10, 6), URL: "https://chk/2",
					}),
				},
			}),
			mustCommit(forge.CommitInput{
				SHA: "0000", Headline: "empty checks", URL: "https://c/0",
				CommittedAt: at(9, 0), AuthorName: "Bot",
			}),
		},
		Comments: []forge.Comment{mustComment(forge.CommentInput{
			Body:      "Looks neat\n### Forged header",
			CreatedAt: at(10, 10), URL: "https://cm/1", Author: "bob",
		})},
		Reviews: []forge.Review{
			mustReview(forge.ReviewInput{
				ID: "r1", StateText: "COMMENTED", Body: "Round 1",
				SubmittedAt: at(10, 20), URL: "https://rv/1",
				Author: "gemini-bot", Commit: "1111",
				Comments: []forge.Comment{
					mustComment(forge.CommentInput{
						Path: "a.go", Line: line(10), Body: "Check this",
						CreatedAt: at(10, 21), URL: "https://rc/1", Author: "gemini-bot",
					}),
					mustComment(forge.CommentInput{
						Path: "b.go", Body: "File note",
						CreatedAt: at(10, 22), URL: "https://rc/2",
					}),
					mustComment(forge.CommentInput{
						Path: "odd\n## ForgedPath.go", Line: line(3),
						Body: "Path note", CreatedAt: at(10, 23), URL: "https://rc/3",
					}),
				},
			}),
			mustReview(forge.ReviewInput{
				ID: "r2", StateText: "APPROVED", Body: "No commit obj",
				SubmittedAt: at(10, 25), URL: "https://rv/2",
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// The linked issue, as the Linear part hands it over.
	day := func(h, m int) time.Time {
		return time.Date(2026, 12, 27, h, m, 0, 0, time.UTC)
	}
	iss, err := tracker.NewIssue(tracker.IssueFields{
		ID: "iss-283", Identifier: "SPA-283", Title: "Automated reviews",
		URL:         "https://linear.app/space-lions/issue/SPA-283",
		Description: "## Acceptance criteria\n\n- **AC1:** works.",
		Priority:    "High", CreatedAt: day(8, 0),
		State:     tracker.State{Name: "In Progress", TypeText: "started"},
		Project:   tracker.Project{ID: "p1", Name: "zhongkui"},
		Milestone: tracker.Milestone{ID: "m4", Name: "M4"}, Creator: "Ada",
		History: []tracker.StateChange{{
			StartedAt: day(9, 0), EndedAt: day(10, 0),
			State: tracker.State{Name: "In Progress", TypeText: "started"},
		}, {
			StartedAt: day(8, 0), EndedAt: day(9, 0),
			State: tracker.State{Name: "Todo", TypeText: "unstarted"},
		}},
		Links: []tracker.Link{{Text: "blocks", Identifier: "SPA-284"}},
		LinkedFrom: []tracker.Link{
			{Text: "related", Identifier: "SPA-282"},
		},
		Attachments: []tracker.Attachment{{
			ID: "a1", URL: "https://github.com/spacelions/zhongkui/pull/42",
		}},
		Comments: []tracker.Comment{{
			ID: "lc1", Author: "Ada", Body: "Root note\n## Fake section",
			URL: "https://lc/1", CreatedAt: day(8, 30), EditedAt: day(8, 35),
		}, {
			ID: "lc2", Parent: "lc1", Author: "Bob", Body: "Reply note",
			URL: "https://lc/2", CreatedAt: day(8, 40),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	files, err := Render(Input{
		PullRequest:  pull,
		MainSHA:      "2222",
		Issue:        &iss,
		ChangedFiles: []string{"a.go", "b.go", "odd\nline.go", "cr\rfile.go"},
		DiffPatch:    []byte("+line\n"),
		AgentsMD:     []byte("# Pinned AGENTS\n"),
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	wantChanged := "a.go\nb.go\n\"odd\\nline.go\"\n\"cr\\rfile.go\"\n"
	if string(files["changed-files.txt"]) != wantChanged {
		t.Errorf("changed-files.txt = %q, want %q",
			files["changed-files.txt"], wantChanged)
	}
	if string(files["AGENTS.md"]) != "# Pinned AGENTS\n" {
		t.Errorf("AGENTS.md = %q", files["AGENTS.md"])
	}
	pullMD := string(files["pull-request.md"])
	for _, want := range []string{
		"# Pull Request spacelions/zhongkui#42",
		"- State: open (draft: false)",
		"- Pinned main: 2222",
		"> Full body\n>\n> ## Reviews\n> forged section\n> ## BareCR",
		`- Check "Lint": CheckRun (app=github-actions id=15368): ` +
			"status=COMPLETED conclusion=SUCCESS created= " +
			"completed=2026-12-27T10:06:00Z url=\n",
		`- Check "ci/legacy": StatusContext: state=SUCCESS ` +
			"created=2026-12-27T10:06:00Z completed= url=https://chk/2\n",
		"- Checks: none",
		"### Comment by bob",
		"> Looks neat\n> ### Forged header",
		"### Review r1 by gemini-bot (COMMENTED, commit 1111",
		"#### Inline comment on a.go:10",
		"#### Inline comment on b.go:n/a by unknown",
		`#### Inline comment on "odd\n## ForgedPath.go":3`,
		"### Review r2 by unknown (APPROVED, commit ,",
	} {
		if !strings.Contains(pullMD, want) {
			t.Errorf("pull-request.md missing %q:\n%s", want, pullMD)
		}
	}
	if strings.Contains(pullMD, "\n### Forged header") ||
		strings.Contains(pullMD, "\r## BareCR") ||
		strings.Contains(pullMD, "\n## ForgedPath.go") {
		t.Errorf("untrusted heading was not quoted:\n%s", pullMD)
	}

	issueMD := string(files["issue.md"])
	_, hist, _ := strings.Cut(issueMD, "## Status history")
	todoIdx := strings.Index(hist, "Todo (unstarted)")
	progIdx := strings.Index(hist, "In Progress (started)")
	if todoIdx < 0 || progIdx < 0 || todoIdx > progIdx {
		t.Errorf("status history not chronologically sorted:\n%s", issueMD)
	}
	for _, want := range []string{
		"# Issue SPA-283: Automated reviews",
		"> ## Acceptance criteria\n>\n> - **AC1:** works.",
		"- Relation blocks -> SPA-284",
		"- Inverse relation related <- SPA-282",
		"- Attachment a1: https://github.com/spacelions/zhongkui/pull/42",
		"### Ada at 2026-12-27T08:30:00Z edited=2026-12-27T08:35:00Z",
		"> Root note\n> ## Fake section",
		"#### Reply: Bob at 2026-12-27T08:40:00Z",
		"> Reply note",
	} {
		if !strings.Contains(issueMD, want) {
			t.Errorf("issue.md missing %q:\n%s", want, issueMD)
		}
	}
	if strings.Contains(issueMD, "\n## Fake section") {
		t.Errorf("untrusted issue heading was not quoted:\n%s", issueMD)
	}
	// The whole issue.md, line for line.
	if issueMD != wantIssueMD {
		t.Errorf("issue.md =\n%s\nwant\n%s", issueMD, wantIssueMD)
	}

	// Empty issue history, relations, and comments.
	emptyIss, err := tracker.NewIssue(tracker.IssueFields{
		ID: "iss-1", Identifier: "SPA-1", CreatedAt: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	emptyFiles, err := Render(Input{PullRequest: pull, Issue: &emptyIss})
	if err != nil {
		t.Fatalf("Render(empty issue): %v", err)
	}
	emptyMD := string(emptyFiles["issue.md"])
	if !strings.Contains(emptyMD, "## Status history\n\nNone.") ||
		!strings.Contains(emptyMD, "## Threaded comments\n\nNone.") ||
		strings.Contains(emptyMD, "## Links and attachments") ||
		emptyMD != wantEmptyIssueMD {
		t.Errorf("unexpected empty issue.md:\n%s", emptyMD)
	}
}

// wantIssueMD is the whole issue.md for the linked issue of
// TestRenderFullPullRequestIssueAndQuoting.
const wantIssueMD = `# Issue SPA-283: Automated reviews

- URL: https://linear.app/space-lions/issue/SPA-283
- State: In Progress (started)
- Priority: High
- Project: zhongkui
- Milestone: M4
- Creator: Ada
- Created: 2026-12-27T08:00:00Z

## Description

> ## Acceptance criteria
>
> - **AC1:** works.

## Status history

- 2026-12-27T08:00:00Z: Todo (unstarted) ended=2026-12-27T09:00:00Z
- 2026-12-27T09:00:00Z: In Progress (started) ended=2026-12-27T10:00:00Z

## Links and attachments

- Relation blocks -> SPA-284
- Inverse relation related <- SPA-282
- Attachment a1: https://github.com/spacelions/zhongkui/pull/42

## Threaded comments

### Ada at 2026-12-27T08:30:00Z edited=2026-12-27T08:35:00Z (https://lc/1)

> Root note
> ## Fake section

#### Reply: Bob at 2026-12-27T08:40:00Z (https://lc/2)

> Reply note

`

// wantEmptyIssueMD is the issue.md that main rendered for an issue with
// nothing in its lists.
const wantEmptyIssueMD = `# Issue SPA-1: 

- URL: 
- State:  ()
- Priority: 
- Project: 
- Milestone: 
- Creator: 
- Created: 2026-12-27T10:00:00Z

## Description

>

## Status history

None.

## Threaded comments

None.

`
