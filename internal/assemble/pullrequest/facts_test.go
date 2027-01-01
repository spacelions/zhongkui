package pullrequest

import (
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"

	"github.com/spacelions/zhongkui/internal/assemble"
	"github.com/spacelions/zhongkui/internal/workflow"
)

const validSettingsTOML = `
[protected]
documents = ["AGENTS.md", "docs/workflow/**"]
files = [".zhongkui/**", ".golangci.yml", "**/.gitattributes"]

[roles.coding]
vendor = "claude"
model = "sonnet"

[roles.fixing]
vendor = "claude"
model = "sonnet"
stronger_model = "opus"
max_rounds = 3

[roles.conflicts]
vendor = "claude"
model = "opus"

[roles.acceptance]
vendor = "gemini"
model = "gemini-4-neon-xhigh"

[roles.rules]
vendor = "claude"
model = "opus"
`

const validSettingsWithScanTOML = validSettingsTOML + `
[questions."the security needs a review"]
yes_if = [
  { fact = "changed files", matches = ["internal/auth/**", ".zhongkui/**"] },
  { fact = "added lines", contains = ["os/exec", "net/http"] },
]
`

func mustBaseOutcome(name string, outcome forge.CheckOutcome) forge.RequiredCheckOutcome {
	rc, err := forge.NewRequiredCheckOutcome(name, outcome, "", false, false)
	if err != nil {
		panic(err)
	}
	return rc
}

func baseFacts() Facts {
	return Facts{
		Repository:  "spacelions/zhongkui",
		Number:      140,
		Followed:    true,
		State:       forge.PullRequestOpen,
		Title:       "feat(workflow)[SPA-283]: add pure rules",
		HeadSHA:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ForgePoll:   PollHealth{Service: "GitHub", Current: true},
		TrackerPoll: PollHealth{Service: "Linear", Current: true},
		Fork:        assemble.Fact[bool]{Presence: assemble.Known, Value: false},
		MainSHA:     "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Settings: SettingsFact{
			Presence: assemble.Known, Content: validSettingsTOML,
		},
		Rules: assemble.Known,
		RequiredChecks: []forge.RequiredCheckOutcome{
			mustBaseOutcome("Lint", forge.CheckMissing),
			mustBaseOutcome("Protected files", forge.CheckMissing),
		},
		Issue: LinkedIssueFact{
			Presence:    assemble.Known,
			Description: "## Acceptance criteria\n\n- **AC1:** works.\n",
		},
	}
}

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

func TestInputKeyAndCheckEnded(t *testing.T) {
	if (Input{}).Key() != "" ||
		(Input{Head: "abc", Detail: "ac1"}).Key() != "3:abc:ac1" {
		t.Fatalf("Input.Key mismatch")
	}

	f := baseFacts()
	if ended, _ := CheckEnded(f); ended {
		t.Fatal("open followed pull request should not be ended")
	}

	unfollowed := f
	unfollowed.Followed = false
	unfollowed.ForgePoll = PollHealth{Current: false, Failure: "timeout"}
	if ended, reason := CheckEnded(unfollowed); !ended ||
		!strings.Contains(reason, "no longer followed") {
		t.Fatalf("unfollowed = (%v, %q), want ended", ended, reason)
	}

	failedMerged := f
	failedMerged.State = forge.PullRequestMerged
	failedMerged.ForgePoll = PollHealth{Current: false, Failure: "503"}
	if ended, _ := CheckEnded(failedMerged); ended {
		t.Fatal("failed GitHub read must not prove closure")
	}

	for _, tc := range []struct {
		name  string
		mut   func(*Facts)
		match string
	}{
		{"merged", func(p *Facts) { p.State = forge.PullRequestMerged }, "merged"},
		{"closed", func(p *Facts) { p.State = forge.PullRequestClosed }, "closed"},
		{"removed", func(p *Facts) { p.Removed = true }, "removed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f
			tc.mut(&p)
			ev := BuildFacts(p)
			if ev.Outcome != FactsEnded ||
				!strings.Contains(ev.Reason, tc.match) {
				t.Fatalf("BuildFacts = %+v, want FactsEnded (%s)",
					ev, tc.match)
			}
		})
	}
}

func TestBuildFactsEligibilityGates(t *testing.T) {
	due := time.Date(2026, 12, 27, 12, 5, 0, 0, time.UTC)

	tests := []struct {
		name        string
		mut         func(*Facts)
		wantOutcome FactsOutcome
		wantReason  string
		wantDue     time.Time
	}{
		{
			name:        "ready open pull request with linked issue",
			mut:         func(*Facts) {},
			wantOutcome: FactsReady,
		},
		{
			name: "SPA-0 succeeds even when Linear poll failed",
			mut: func(p *Facts) {
				p.Title = "docs(readme)[SPA-0]: clarify note"
				p.TrackerPoll = PollHealth{Current: false, Failure: "Linear 502"}
				p.Issue = LinkedIssueFact{Presence: assemble.Absent}
			},
			wantOutcome: FactsReady,
		},
		{
			name:        "legacy explicit flag",
			mut:         func(p *Facts) { p.Legacy = true },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name:        "legacy missing main SHA",
			mut:         func(p *Facts) { p.MainSHA = "" },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name: "legacy missing fork origin",
			mut: func(p *Facts) {
				p.Fork = assemble.Fact[bool]{Presence: assemble.Unavailable}
			},
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name:        "legacy missing rules without explicit reason",
			mut:         func(p *Facts) { p.Rules = assemble.Unavailable },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name: "GitHub poll failed waits with server deadline",
			mut: func(p *Facts) {
				p.ForgePoll = PollHealth{
					Current: false, Failure: "rate limited", Until: due,
				}
			},
			wantOutcome: FactsWait,
			wantReason:  "rate limited",
			wantDue:     due,
		},
		{
			name: "GitHub poll not current default message",
			mut: func(p *Facts) {
				p.ForgePoll = PollHealth{Service: "GitHub", Current: false}
			},
			wantOutcome: FactsWait,
			wantReason:  "waiting for current GitHub poll",
		},
		{
			name:        "unknown pull request state waits",
			mut:         func(p *Facts) { p.State = "" },
			wantOutcome: FactsWait,
			wantReason:  "state is unknown",
		},
		{
			name: "fork rejected before settings or fetch",
			mut: func(p *Facts) {
				p.Fork = assemble.Fact[bool]{Presence: assemble.Known, Value: true}
				p.Settings = SettingsFact{Presence: assemble.Absent}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "fork",
		},
		{
			name: "missing config opts out",
			mut: func(p *Facts) {
				p.Settings = SettingsFact{Presence: assemble.Absent}
			},
			wantOutcome: FactsOptOut,
			wantReason:  "no .zhongkui/config.toml",
		},
		{
			name:        "truncated main rules blocks pull request",
			mut:         func(p *Facts) { p.RulesTruncated = true },
			wantOutcome: FactsBlocked,
			wantReason:  "GitHub truncated main rules",
		},
		{
			name: "truncated pull request lists block and name lists",
			mut: func(p *Facts) {
				p.TruncatedLists = []string{"checks", "reviews"}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "GitHub truncated checks, reviews",
		},
		{
			name: "unreadable classic protection blocks with reason",
			mut: func(p *Facts) {
				p.Rules = assemble.Unavailable
				p.RulesReason = "classic branch protection unreadable"
			},
			wantOutcome: FactsBlocked,
			wantReason:  "classic branch protection unreadable",
		},
		{
			name: "unreadable settings blocks with reason",
			mut: func(p *Facts) {
				p.Settings = SettingsFact{
					Presence: assemble.Unavailable,
					Reason:   "settings blob is binary",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "settings blob is binary",
		},
		{
			name: "invalid settings TOML blocks",
			mut: func(p *Facts) {
				p.Settings = SettingsFact{
					Presence: assemble.Known,
					Content:  "[roles.acceptance]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "is not gemini",
		},
		{
			name: "no roles configured opts out",
			mut: func(p *Facts) {
				p.Settings = SettingsFact{
					Presence: assemble.Known,
					Content:  "[protected]\ndocuments = [\"AGENTS.md\"]\n",
				}
			},
			wantOutcome: FactsOptOut,
			wantReason:  "no roles configured",
		},
		{
			name: "missing acceptance role while coding set blocks",
			mut: func(p *Facts) {
				p.Settings = SettingsFact{
					Presence: assemble.Known,
					Content:  "[roles.coding]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "roles.acceptance is not configured",
		},
		{
			name:        "missing head SHA waits",
			mut:         func(p *Facts) { p.HeadSHA = "" },
			wantOutcome: FactsWait,
			wantReason:  "head commit is unknown",
		},
		{
			name: "missing named issue blocks",
			mut: func(p *Facts) {
				p.Issue = LinkedIssueFact{Presence: assemble.Absent}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "SPA-283 was not found",
		},
		{
			name: "missing criteria section asks for clarification",
			mut: func(p *Facts) {
				p.Issue = LinkedIssueFact{
					Presence:    assemble.Known,
					Description: "## Summary\nNo criteria.",
				}
			},
			wantOutcome: FactsAsk,
			wantReason:  "acceptance criteria section not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := baseFacts()
			tc.mut(&p)
			ev := BuildFacts(p)
			if ev.Outcome != tc.wantOutcome {
				t.Fatalf("Outcome = %q, want %q (reason: %q)",
					ev.Outcome, tc.wantOutcome, ev.Reason)
			}
			if tc.wantReason != "" && !strings.Contains(ev.Reason, tc.wantReason) {
				t.Fatalf("Reason = %q, want substring %q",
					ev.Reason, tc.wantReason)
			}
			if !ev.Due.Equal(tc.wantDue) {
				t.Fatalf("Due = %v, want %v", ev.Due, tc.wantDue)
			}
		})
	}
}

func TestResolveCriteriaPresenceDistinction(t *testing.T) {
	due := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)

	ref, fact, out := ResolveCriteria(
		"chore(nix)[SPA-0]: bump",
		PollHealth{Current: false, Failure: "Linear down"},
		LinkedIssueFact{Presence: assemble.Absent},
	)
	if ref.Kind != IssueSkip || fact.Presence != assemble.Known ||
		fact.Value.HasIssue || fact.Value.Text != "" || out != FactsReady {
		t.Fatalf("SPA-0 = (%+v, %+v, %q), want Known empty list",
			ref, fact, out)
	}

	ref, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		PollHealth{Current: false, Failure: "Linear 500", Until: due},
		LinkedIssueFact{},
	)
	if ref.Identifier != "SPA-283" || fact.Presence != assemble.Unavailable ||
		!fact.Value.HasIssue || out != FactsWait || !fact.Due.Equal(due) {
		t.Fatalf("linear fail = (%+v, %+v, %q)", ref, fact, out)
	}

	_, fact, _ = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		PollHealth{Service: "Linear", Current: false},
		LinkedIssueFact{},
	)
	if fact.Reason != "waiting for current Linear poll" {
		t.Fatalf("tracker not current = %+v", fact)
	}

	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		PollHealth{Current: true},
		LinkedIssueFact{Presence: assemble.Absent},
	)
	if fact.Presence != assemble.Absent || out != FactsBlocked ||
		!strings.Contains(fact.Reason, "was not found") {
		t.Fatalf("missing issue = (%+v, %q)", fact, out)
	}

	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		PollHealth{Current: true},
		LinkedIssueFact{Presence: assemble.Unavailable},
	)
	if fact.Presence != assemble.Unavailable || out != FactsWait ||
		!strings.Contains(fact.Reason, "is unreadable") {
		t.Fatalf("unreadable issue = (%+v, %q)", fact, out)
	}

	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		PollHealth{Current: true},
		LinkedIssueFact{Presence: assemble.Known, Ambiguous: true},
	)
	if out != FactsBlocked || !strings.Contains(fact.Reason, "multiple issues") {
		t.Fatalf("ambiguous issue = (%+v, %q)", fact, out)
	}

	_, fact, out = ResolveCriteria(
		"feat(x)[SPA-283]: test",
		PollHealth{Service: "Linear", Current: true},
		LinkedIssueFact{
			Presence:       assemble.Known,
			TruncatedLists: []string{"stateHistory"},
		},
	)
	if out != FactsBlocked ||
		!strings.Contains(fact.Reason, "Linear truncated stateHistory") {
		t.Fatalf("truncated issue = (%+v, %q)", fact, out)
	}
}

func TestRequireDiff(t *testing.T) {
	f := baseFacts()
	due := time.Date(2026, 12, 27, 12, 5, 0, 0, time.UTC)

	f.Diff = DiffFact{Presence: assemble.Absent}
	if _, act, ok := RequireDiff(f); ok || act.Kind != workflow.ActionNeed {
		t.Fatalf("absent diff = (%+v, %v), want ActionNeed", act, ok)
	}

	f.Diff = DiffFact{
		Presence: assemble.Known, MainSHA: "oldmain", HeadSHA: f.HeadSHA,
		ChangedFiles: []string{"internal/a.go"},
	}
	if _, act, ok := RequireDiff(f); ok || act.Kind != workflow.ActionNeed {
		t.Fatalf("stale diff = (%+v, %v), want ActionNeed", act, ok)
	}

	f.Diff = DiffFact{
		Presence: assemble.Unavailable, MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
		Reason: "fetch timed out", Due: due,
	}
	if _, act, ok := RequireDiff(f); ok || act.Kind != workflow.ActionWait ||
		act.Reason != "fetch timed out" || !act.Due.Equal(due) {
		t.Fatalf("unavailable diff = (%+v, %v), want ActionWait", act, ok)
	}

	f.Diff = DiffFact{
		Presence: assemble.Unavailable, MainSHA: f.MainSHA, HeadSHA: "oldhead",
		Reason: "fetch timed out", Due: due,
	}
	if _, act, ok := RequireDiff(f); ok || act.Kind != workflow.ActionNeed ||
		!act.Due.IsZero() {
		t.Fatalf("stale-head unavailable diff = (%+v, %v), want ActionNeed",
			act, ok)
	}

	f.Diff = DiffFact{
		Presence: assemble.Unavailable, MainSHA: "oldmain", HeadSHA: f.HeadSHA,
		Reason: "fetch timed out", Due: due,
	}
	if _, act, ok := RequireDiff(f); ok || act.Kind != workflow.ActionNeed ||
		!act.Due.IsZero() {
		t.Fatalf("stale-main unavailable diff = (%+v, %v), want ActionNeed",
			act, ok)
	}

	f.Diff = DiffFact{
		Presence: assemble.Known, MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
		ChangedFiles: []string{"internal/workflow/next.go"},
	}
	got, act, ok := RequireDiff(f)
	if !ok || act != (workflow.Action{}) || len(got.ChangedFiles) != 1 {
		t.Fatalf("matching diff = (%+v, %+v, %v), want ok", got, act, ok)
	}
}
