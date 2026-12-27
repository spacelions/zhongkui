package workflow

import (
	"strings"
	"testing"
	"time"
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

func basePRFacts() PRFacts {
	return PRFacts{
		Repository: "spacelions/zhongkui",
		Number:     140,
		Followed:   true,
		State:      "OPEN",
		Title:      "feat(workflow)[SPA-283]: add pure rules",
		HeadSHA:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		GitHubLook: LookHealth{Current: true},
		LinearLook: LookHealth{Current: true},
		Fork:       Fact[bool]{Presence: Known, Value: false},
		MainSHA:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Settings:   Fact[string]{Presence: Known, Value: validSettingsTOML},
		Rules:      Known,
		RequiredChecks: []RequiredCheck{
			{Name: "Lint", AppID: 15368},
			{Name: "Protected files", AppID: 6324361},
		},
		Issue: LinkedIssueFact{
			Presence:    Known,
			Description: "## Acceptance criteria\n\n- **AC1:** works.\n",
		},
	}
}

func TestCheckEndedAndFailedLook(t *testing.T) {
	f := basePRFacts()
	if ended, _ := CheckEnded(f); ended {
		t.Fatal("open followed PR should not be ended")
	}

	// Unfollowed ends immediately even if GitHub look failed.
	unfollowed := f
	unfollowed.Followed = false
	unfollowed.GitHubLook = LookHealth{Current: false, Failure: "timeout"}
	if ended, reason := CheckEnded(unfollowed); !ended ||
		!strings.Contains(reason, "no longer followed") {
		t.Fatalf("unfollowed = (%v, %q), want ended", ended, reason)
	}

	// Failed GitHub read proves no closure, merge or removal.
	failedMerged := f
	failedMerged.State = "MERGED"
	failedMerged.GitHubLook = LookHealth{Current: false, Failure: "503"}
	if ended, _ := CheckEnded(failedMerged); ended {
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
			ev := EvaluateFacts(p)
			if ev.Outcome != FactsEnded ||
				!strings.Contains(ev.Reason, tc.match) {
				t.Fatalf("EvaluateFacts = %+v, want FactsEnded (%s)",
					ev, tc.match)
			}
		})
	}
}

func TestEvaluateFactsEligibilityGates(t *testing.T) {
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
				p.LinearLook = LookHealth{Current: false, Failure: "Linear 502"}
				p.Issue = LinkedIssueFact{Presence: Absent}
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
			name:        "legacy missing fork origin",
			mut:         func(p *PRFacts) { p.Fork = Fact[bool]{Presence: Unavailable} },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name:        "legacy missing rules without explicit reason",
			mut:         func(p *PRFacts) { p.Rules = Unavailable },
			wantOutcome: FactsLegacy,
			wantReason:  "legacy",
		},
		{
			name: "GitHub poll failed waits with server deadline",
			mut: func(p *PRFacts) {
				p.GitHubLook = LookHealth{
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
				p.GitHubLook = LookHealth{Current: false}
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
				p.Fork = Fact[bool]{Presence: Known, Value: true}
				p.Settings = Fact[string]{Presence: Absent}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "fork",
		},
		{
			name: "missing config opts out",
			mut: func(p *PRFacts) {
				p.Settings = Fact[string]{Presence: Absent}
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
				p.Rules = Unavailable
				p.RulesReason = "classic branch protection unreadable"
			},
			wantOutcome: FactsBlocked,
			wantReason:  "classic branch protection unreadable",
		},
		{
			name: "unreadable settings blocks with reason",
			mut: func(p *PRFacts) {
				p.Settings = Fact[string]{
					Presence: Unavailable, Reason: "settings blob is binary",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "settings blob is binary",
		},
		{
			name: "invalid settings TOML blocks",
			mut: func(p *PRFacts) {
				p.Settings = Fact[string]{
					Presence: Known,
					Value:    "[roles.acceptance]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
				}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "is not gemini",
		},
		{
			name: "no roles configured opts out",
			mut: func(p *PRFacts) {
				p.Settings = Fact[string]{
					Presence: Known,
					Value:    "[protected]\ndocuments = [\"AGENTS.md\"]\n",
				}
			},
			wantOutcome: FactsOptOut,
			wantReason:  "no roles configured",
		},
		{
			name: "missing acceptance role while coding set blocks",
			mut: func(p *PRFacts) {
				p.Settings = Fact[string]{
					Presence: Known,
					Value:    "[roles.coding]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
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
				p.Issue = LinkedIssueFact{Presence: Absent}
			},
			wantOutcome: FactsBlocked,
			wantReason:  "SPA-283 was not found",
		},
		{
			name: "missing criteria section asks for clarification",
			mut: func(p *PRFacts) {
				p.Issue = LinkedIssueFact{
					Presence: Known, Description: "## Summary\nNo criteria.",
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
			ev := EvaluateFacts(p)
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

func TestRequireDiff(t *testing.T) {
	f := basePRFacts()
	due := time.Date(2026, 12, 27, 12, 5, 0, 0, time.UTC)

	// Absent diff requests diff at pinned commits.
	f.Diff = Fact[DiffEvidence]{Presence: Absent}
	if _, act, ok := RequireDiff(f); ok || act.Kind != ActionNeed {
		t.Fatalf("absent diff = (%+v, %v), want ActionNeed", act, ok)
	}

	// Stale cached diff (mismatched main or head) requests fresh diff.
	f.Diff = Fact[DiffEvidence]{
		Presence: Known,
		Value: DiffEvidence{
			MainSHA: "oldmain", HeadSHA: f.HeadSHA,
			ChangedFiles: []string{"internal/a.go"},
		},
	}
	if _, act, ok := RequireDiff(f); ok || act.Kind != ActionNeed {
		t.Fatalf("stale diff = (%+v, %v), want ActionNeed", act, ok)
	}

	// Unavailable diff (fetch failure) waits until retry deadline.
	f.Diff = Fact[DiffEvidence]{
		Presence: Unavailable, Reason: "fetch timed out", Due: due,
	}
	if _, act, ok := RequireDiff(f); ok || act.Kind != ActionWait ||
		act.Reason != "fetch timed out" || !act.Due.Equal(due) {
		t.Fatalf("unavailable diff = (%+v, %v), want ActionWait", act, ok)
	}

	// Matching pinned diff passes.
	f.Diff = Fact[DiffEvidence]{
		Presence: Known,
		Value: DiffEvidence{
			MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
			MergeBase:    f.MainSHA,
			ChangedFiles: []string{"internal/workflow/next.go"},
		},
	}
	got, act, ok := RequireDiff(f)
	if !ok || act != (Action{}) || len(got.ChangedFiles) != 1 {
		t.Fatalf("matching diff = (%+v, %+v, %v), want ok", got, act, ok)
	}
}
