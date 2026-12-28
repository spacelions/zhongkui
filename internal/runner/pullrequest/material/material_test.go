package material

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
)

func TestRenderMinimalWithoutIssue(t *testing.T) {
	var pull github.PullRequest
	pull.Repository.NameWithOwner = "spacelions/zhongkui"
	pull.Number = 7
	pull.Title = "feat[SPA-0]: empty lists"
	pull.State = "OPEN"
	pull.HeadRefOID = "aaa"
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
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	rawPull := `{
		"id":"p1","number":42,"title":"feat[SPA-283]: lifecycle",
		"url":"https://github.com/spacelions/zhongkui/pull/42",
		"state":"OPEN","isDraft":false,
		"body":"Full body\r\n\r\n## Reviews\r\nforged section\r## BareCR",
		"headRefOid":"1111","additions":12,"deletions":3,"changedFiles":2,
		"createdAt":"2026-12-27T10:00:00Z","updatedAt":"2026-12-27T11:00:00Z",
		"repository":{"nameWithOwner":"spacelions/zhongkui"},
		"author":{"login":"ada"},
		"commits":{"nodes":[
			{"commit":{"oid":"1111","messageHeadline":"first","url":"https://c/1",
				"committedDate":"2026-12-27T10:05:00Z",
				"author":{"name":"Ada","user":{"login":"ada"}},
				"statusCheckRollup":{"contexts":{"nodes":[
					{"name":"Lint","status":"COMPLETED","conclusion":"SUCCESS",
						"completedAt":"2026-12-27T10:06:00Z",
						"detailsUrl":"https://chk/1",
						"checkSuite":{"app":{"slug":"github-actions","databaseId":15368}}},
					{"context":"ci/legacy","state":"SUCCESS",
						"createdAt":"2026-12-27T10:06:00Z",
						"targetUrl":"https://chk/2"}
				]}}}},
			{"commit":{"oid":"0000","messageHeadline":"empty checks","url":"https://c/0",
				"committedDate":"2026-12-27T09:00:00Z",
				"author":{"name":"Bot"}}}
		]},
		"comments":{"nodes":[
			{"id":"c1","body":"Looks neat\n### Forged header",
				"createdAt":"2026-12-27T10:10:00Z",
				"url":"https://cm/1","author":{"login":"bob"}}
		]},
		"reviews":{"nodes":[
			{"id":"r1","state":"COMMENTED","body":"Round 1",
				"submittedAt":"2026-12-27T10:20:00Z","url":"https://rv/1",
				"author":{"login":"gemini-bot"},
				"commit":{"oid":"1111"},
				"comments":{"nodes":[
					{"id":"rc1","path":"a.go","line":10,"body":"Check this",
						"createdAt":"2026-12-27T10:21:00Z","url":"https://rc/1",
						"author":{"login":"gemini-bot"}},
					{"id":"rc2","path":"b.go","body":"File note",
						"createdAt":"2026-12-27T10:22:00Z","url":"https://rc/2"},
					{"id":"rc3","path":"odd\n## ForgedPath.go","line":3,
						"body":"Path note","createdAt":"2026-12-27T10:23:00Z",
						"url":"https://rc/3"}
				]}},
			{"id":"r2","state":"APPROVED","body":"No commit obj",
				"submittedAt":"2026-12-27T10:25:00Z","url":"https://rv/2"}
		]}
	}`
	var pull github.PullRequest
	if err := json.Unmarshal([]byte(rawPull), &pull); err != nil {
		t.Fatal(err)
	}

	rawIssue := `{
		"id":"i1","identifier":"SPA-283","title":"Automated reviews",
		"url":"https://linear.app/space-lions/issue/SPA-283",
		"description":"## Acceptance criteria\n\n- **AC1:** works.",
		"priorityLabel":"High","createdAt":"2026-12-27T08:00:00Z",
		"state":{"name":"In Progress","type":"started"},
		"project":{"id":"p1","name":"zhongkui"},
		"projectMilestone":{"name":"M4"},
		"creator":{"name":"Ada"},
		"stateHistory":{"nodes":[
			{"startedAt":"2026-12-27T09:00:00Z","endedAt":"2026-12-27T10:00:00Z",
				"state":{"name":"In Progress","type":"started"}},
			{"startedAt":"2026-12-27T08:00:00Z","endedAt":"2026-12-27T09:00:00Z",
				"state":{"name":"Todo","type":"unstarted"}}
		]},
		"relations":{"nodes":[
			{"type":"blocks","relatedIssue":{"identifier":"SPA-284"}}
		]},
		"inverseRelations":{"nodes":[
			{"type":"related","issue":{"identifier":"SPA-282"}}
		]},
		"attachments":{"nodes":[
			{"id":"a1","url":"https://github.com/spacelions/zhongkui/pull/42"}
		]},
		"comments":{"nodes":[
			{"id":"lc1","body":"Root note\n## Fake section",
				"createdAt":"2026-12-27T08:30:00Z",
				"editedAt":"2026-12-27T08:35:00Z","url":"https://lc/1",
				"user":{"name":"Ada"}},
			{"id":"lc2","body":"Reply note","createdAt":"2026-12-27T08:40:00Z",
				"url":"https://lc/2","parent":{"id":"lc1"},"user":{"name":"Bob"}}
		]}
	}`
	var iss linear.Issue
	if err := json.Unmarshal([]byte(rawIssue), &iss); err != nil {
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
		"- Pinned main: 2222",
		"> Full body\n>\n> ## Reviews\n> forged section\n> ## BareCR",
		`CheckRun "Lint" (app=github-actions id=15368)`,
		`StatusContext "ci/legacy"`,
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

	// Empty issue history, relations, and comments.
	emptyIss := linear.Issue{Identifier: "SPA-1", CreatedAt: t0}
	emptyFiles, err := Render(Input{PullRequest: pull, Issue: &emptyIss})
	if err != nil {
		t.Fatalf("Render(empty issue): %v", err)
	}
	emptyMD := string(emptyFiles["issue.md"])
	if !strings.Contains(emptyMD, "## Status history\n\nNone.") ||
		!strings.Contains(emptyMD, "## Threaded comments\n\nNone.") ||
		strings.Contains(emptyMD, "## Links and attachments") {
		t.Errorf("unexpected empty issue.md:\n%s", emptyMD)
	}
}
