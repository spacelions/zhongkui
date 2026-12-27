package assemble

import (
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/workflow"
)

const validPRSettingsTOML = `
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

const validPRSettingsWithScanTOML = validPRSettingsTOML + `
[questions."the security needs a review"]
yes_if = [
  { fact = "changed files", matches = ["internal/auth/**", ".zhongkui/**"] },
  { fact = "added lines", contains = ["os/exec", "net/http"] },
]
`

func basePRFacts() PRFacts {
	return PRFacts{
		Repository: "spacelions/zhongkui",
		Number:     140,
		Followed:   true,
		State:      "OPEN",
		Title:      "feat(workflow)[SPA-283]: add pure rules",
		HeadSHA:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		GitHubLook: LookStatus{Current: true},
		LinearLook: LookStatus{Current: true},
		Fork:       workflow.Fact[bool]{Presence: workflow.Known, Value: false},
		MainSHA:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Settings: SettingsFact{
			Presence: workflow.Known, Content: validPRSettingsTOML,
		},
		Rules: workflow.Known,
		RequiredChecks: []check.RequiredCheck{
			{Name: "Lint", AppID: 15368},
			{Name: "Protected files", AppID: 6324361},
		},
		Issue: LinkedIssueFact{
			Presence:    workflow.Known,
			Description: "## Acceptance criteria\n\n- **AC1:** works.\n",
		},
	}
}

func TestCheckPREndedAndFailedLook(t *testing.T) {
	f := basePRFacts()
	if ended, _ := CheckPREnded(f); ended {
		t.Fatal("open followed PR should not be ended")
	}

	unfollowed := f
	unfollowed.Followed = false
	unfollowed.GitHubLook = LookStatus{Current: false, Failure: "timeout"}
	if ended, reason := CheckPREnded(unfollowed); !ended ||
		!strings.Contains(reason, "no longer followed") {
		t.Fatalf("unfollowed = (%v, %q), want ended", ended, reason)
	}

	failedMerged := f
	failedMerged.State = "MERGED"
	failedMerged.GitHubLook = LookStatus{Current: false, Failure: "503"}
	if ended, _ := CheckPREnded(failedMerged); ended {
		t.Fatal("failed GitHub read must not prove closure")
	}

	for _, tc := range []struct {
		name  string
		mut   func(*PRFacts)
		match string
	}{
		{"merged", func(p *PRFacts) { p.State = "MERGED" }, "merged"},
		{"closed", func(p *PRFacts) { p.State = "CLOSED" }, "closed"},
		{"removed", func(p *PRFacts) { p.Removed = true }, "removed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f
			tc.mut(&p)
			ev := EvaluatePRFacts(p)
			if ev.Outcome != FactsEnded ||
				!strings.Contains(ev.Reason, tc.match) {
				t.Fatalf("EvaluatePRFacts = %+v, want FactsEnded (%s)",
					ev, tc.match)
			}
		})
	}
}

func TestEvaluatePRFactsEligibilityGates(t *testing.T) {
	due := time.Date(2026, 12, 27, 12, 5, 0, 0, time.UTC)

	tests := []struct {
		name        string
		mut         func(*PRFacts)
		wantOutcome FactsOutcome
		wantReason  string
		wantDue     time.Time
	}{
		{
			name:        "ready draft PR with linked issue",
			mut:         func(p *PRFacts) { p.IsDraft = true },
			wantOutcome: FactsReady,
		},
		{
			name: "SPA-0 succeeds even when Linear poll failed",
			mut: func(p *PRFacts) {
				p.Title = "docs(readme)[SPA-0]: clarify note"
				p.LinearLook = LookStatus{Current: false, Failure: "Linear 502"}
				p.Issue = LinkedIssueFact{Presence: workflow.Absent}
			},
			wantOutcome: FactsReady,
		},
		{
			name:        "legacy explicit flag",
			mut:         func(p *PRFacts) { p.Legacy = true },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name:        "legacy missing main SHA",
			mut:         func(p *PRFacts) { p.MainSHA = "" },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name: "legacy missing fork origin",
			mut: func(p *PRFacts) {
				p.Fork = workflow.Fact[bool]{Presence: workflow.Unavailable}
			},
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name:        "legacy missing rules without explicit reason",
			mut:         func(p *PRFacts) { p.Rules = workflow.Unavailable },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name: "GitHub poll failed waits with server deadline",
			mut: func(p *PRFacts) {
				p.GitHubLook = LookStatus{
					Current: false, Failure: "rate limited", Until: due,
				}
			},
			wantOutcome: FactsWait,
			wantReason:  "rate limited",
			wantDue:     due,
		},
		{
			name: "GitHub poll not current default message",
			mut: func(p *PRFacts) {
				p.GitHubLook = LookStatus{Current: false}
			},
			wantOutcome: FactsWait,
			wantReason:  "waiting for current GitHub poll",
		},
		{
			name:        "unknown PR state waits",
			mut:         func(p *PRFacts) { p.State = "" },
			wantOutcome: FactsWait,
			wantReason:  "state is unknown",
		},
		{
			name: "fork rejected before settings or fetch",
			mut: func(p *PRFacts) {
				p.Fork = workflow.Fact[bool]{Presence: workflow.Known, Value: true}
				p.Settings = SettingsFact{Presence: workflow.Absent}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "fork",
		},
		{
			name: "missing config opts out",
			mut: func(p *PRFacts) {
				p.Settings = SettingsFact{Presence: workflow.Absent}
			},
			wantOutcome: FactsOptOut,
			wantReason:  "no .zhongkui/config.toml",
		},
		{
			name:        "truncated main rules blocks PR",
			mut:         func(p *PRFacts) { p.RulesTruncated = true },
			wantOutcome: FactsBlocked,
			wantReason:  "truncated main rules",
		},
		{
			name: "truncated PR lists block PR and name lists",
			mut: func(p *PRFacts) {
				p.TruncatedLists = []string{"checks", "reviews"}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "GitHub truncated checks, reviews",
		},
		{
			name: "unreadable classic protection blocks with reason",
			mut: func(p *PRFacts) {
				p.Rules = workflow.Unavailable
				p.RulesReason = "classic branch protection unreadable"
			},
			wantOutcome: FactsBlocked,
			wantReason:  "classic branch protection unreadable",
		},
		{
			name: "unreadable settings blocks with reason",
			mut: func(p *PRFacts) {
				p.Settings = SettingsFact{
					Presence: workflow.Unavailable,
					Reason:   "settings blob is binary",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "settings blob is binary",
		},
		{
			name: "invalid settings TOML blocks",
			mut: func(p *PRFacts) {
				p.Settings = SettingsFact{
					Presence: workflow.Known,
					Content:  "[roles.acceptance]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "is not gemini",
		},
		{
			name: "no roles configured opts out",
			mut: func(p *PRFacts) {
				p.Settings = SettingsFact{
					Presence: workflow.Known,
					Content:  "[protected]\ndocuments = [\"AGENTS.md\"]\n",
				}
			},
			wantOutcome: FactsOptOut,
			wantReason:  "no roles configured",
		},
		{
			name: "missing acceptance role while coding set blocks",
			mut: func(p *PRFacts) {
				p.Settings = SettingsFact{
					Presence: workflow.Known,
					Content:  "[roles.coding]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "roles.acceptance is not configured",
		},
		{
			name:        "missing head SHA waits",
			mut:         func(p *PRFacts) { p.HeadSHA = "" },
			wantOutcome: FactsWait,
			wantReason:  "head commit is unknown",
		},
		{
			name: "missing named issue blocks",
			mut: func(p *PRFacts) {
				p.Issue = LinkedIssueFact{Presence: workflow.Absent}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "SPA-283 was not found",
		},
		{
			name: "missing criteria section asks for clarification",
			mut: func(p *PRFacts) {
				p.Issue = LinkedIssueFact{
					Presence:    workflow.Known,
					Description: "## Summary\nNo criteria.",
				}
			},
			wantOutcome: FactsAsk,
			wantReason:  "acceptance criteria section not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := basePRFacts()
			tc.mut(&p)
			ev := EvaluatePRFacts(p)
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

func TestResolvePRCriteriaPresenceDistinction(t *testing.T) {
	due := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)

	ref, fact, out := ResolvePRCriteria(
		"chore(nix)[SPA-0]: bump",
		LookStatus{Current: false, Failure: "Linear down"},
		LinkedIssueFact{Presence: workflow.Absent},
	)
	if ref.Kind != check.IssueSkip || fact.Presence != workflow.Known ||
		fact.Value.HasIssue || fact.Value.Text != "" || out != FactsReady {
		t.Fatalf("SPA-0 = (%+v, %+v, %q), want Known empty list",
			ref, fact, out)
	}

	ref, fact, out = ResolvePRCriteria(
		"feat(x)[SPA-283]: test",
		LookStatus{Current: false, Failure: "Linear 500", Until: due},
		LinkedIssueFact{},
	)
	if ref.Identifier != "SPA-283" || fact.Presence != workflow.Unavailable ||
		!fact.Value.HasIssue || out != FactsWait || !fact.Due.Equal(due) {
		t.Fatalf("linear fail = (%+v, %+v, %q)", ref, fact, out)
	}

	_, fact, out = ResolvePRCriteria(
		"feat(x)[SPA-283]: test",
		LookStatus{Current: true},
		LinkedIssueFact{Presence: workflow.Absent},
	)
	if fact.Presence != workflow.Absent || out != FactsBlocked ||
		!strings.Contains(fact.Reason, "was not found") {
		t.Fatalf("missing issue = (%+v, %q)", fact, out)
	}

	_, fact, out = ResolvePRCriteria(
		"feat(x)[SPA-283]: test",
		LookStatus{Current: true},
		LinkedIssueFact{Presence: workflow.Unavailable},
	)
	if fact.Presence != workflow.Unavailable || out != FactsWait ||
		!strings.Contains(fact.Reason, "is unreadable") {
		t.Fatalf("unreadable issue = (%+v, %q)", fact, out)
	}

	_, fact, out = ResolvePRCriteria(
		"feat(x)[SPA-283]: test",
		LookStatus{Current: true},
		LinkedIssueFact{Presence: workflow.Known, Ambiguous: true},
	)
	if out != FactsBlocked || !strings.Contains(fact.Reason, "multiple issues") {
		t.Fatalf("ambiguous issue = (%+v, %q)", fact, out)
	}

	_, fact, out = ResolvePRCriteria(
		"feat(x)[SPA-283]: test",
		LookStatus{Current: true},
		LinkedIssueFact{
			Presence:       workflow.Known,
			TruncatedLists: []string{"stateHistory"},
		},
	)
	if out != FactsBlocked ||
		!strings.Contains(fact.Reason, "Linear truncated stateHistory") {
		t.Fatalf("truncated issue = (%+v, %q)", fact, out)
	}
}

func TestRequirePRDiff(t *testing.T) {
	f := basePRFacts()
	due := time.Date(2026, 12, 27, 12, 5, 0, 0, time.UTC)

	f.Diff = DiffFact{Presence: workflow.Absent}
	if _, act, ok := RequirePRDiff(f); ok || act.Kind != workflow.ActionNeed {
		t.Fatalf("absent diff = (%+v, %v), want ActionNeed", act, ok)
	}

	f.Diff = DiffFact{
		Presence: workflow.Known, MainSHA: "oldmain", HeadSHA: f.HeadSHA,
		ChangedFiles: []string{"internal/a.go"},
	}
	if _, act, ok := RequirePRDiff(f); ok || act.Kind != workflow.ActionNeed {
		t.Fatalf("stale diff = (%+v, %v), want ActionNeed", act, ok)
	}

	f.Diff = DiffFact{
		Presence: workflow.Unavailable, Reason: "fetch timed out", Due: due,
	}
	if _, act, ok := RequirePRDiff(f); ok || act.Kind != workflow.ActionWait ||
		act.Reason != "fetch timed out" || !act.Due.Equal(due) {
		t.Fatalf("unavailable diff = (%+v, %v), want ActionWait", act, ok)
	}

	f.Diff = DiffFact{
		Presence: workflow.Known, MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
		MergeBase:    f.MainSHA,
		ChangedFiles: []string{"internal/workflow/next.go"},
	}
	got, act, ok := RequirePRDiff(f)
	if !ok || act != (workflow.Action{}) || len(got.ChangedFiles) != 1 {
		t.Fatalf("matching diff = (%+v, %+v, %v), want ok", got, act, ok)
	}
}
