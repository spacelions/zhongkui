package workflow

import (
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
)

func TestChooseReviewPath(t *testing.T) {
	protected := config.Protected{
		Documents: []string{"AGENTS.md", "docs/workflow/**"},
		Files:     []string{".zhongkui/**", "**/.gitattributes", "flake.nix"},
	}
	tests := []struct {
		name      string
		protected config.Protected
		changed   []string
		want      ReviewPath
	}{
		{
			name:      "empty changed list takes full path",
			protected: protected,
			changed:   nil,
			want:      PathFull,
		},
		{
			name:      "unprotected docs only skips with Mac folding",
			protected: protected,
			changed:   []string{"readme.md", "DOCS/notes/guide.md"},
			want:      PathSkip,
		},
		{
			name:      "protected workflow doc with ligature uses protected docs",
			protected: protected,
			changed:   []string{"docs/work\ufb02ow/README.md"},
			want:      PathProtectedDocs,
		},
		{
			name:      "AGENTS.md skips when unprotected in another repo",
			protected: config.Protected{},
			changed:   []string{"AGENTS.md"},
			want:      PathSkip,
		},
		{
			name:      "protected documents only uses protected-document path",
			protected: protected,
			changed:   []string{"AGENTS.md", "docs/workflow/README.md"},
			want:      PathProtectedDocs,
		},
		{
			name:      "protected non-document under docs/workflow forces full",
			protected: protected,
			changed:   []string{"docs/workflow/.gitattributes"},
			want:      PathFull,
		},
		{
			name:      "mix of protected doc and unprotected doc takes full",
			protected: protected,
			changed:   []string{"AGENTS.md", "README.md"},
			want:      PathFull,
		},
		{
			name:      "code change takes full path",
			protected: protected,
			changed:   []string{"internal/workflow/steps.go"},
			want:      PathFull,
		},
		{
			name:      "protected non-document file always takes full",
			protected: protected,
			changed:   []string{"flake.nix"},
			want:      PathFull,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ChooseReviewPath(tc.protected, tc.changed); got != tc.want {
				t.Errorf("ChooseReviewPath = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEvaluateSecurityQuestion(t *testing.T) {
	scanRule := &config.Question{
		YesIf: []config.Rule{
			{
				Fact:    config.FactChangedFiles,
				Matches: []string{"internal/auth/**", ".zhongkui/**"},
			},
			{
				Fact:     config.FactAddedLines,
				Contains: []string{"os/exec", "os.Getenv"},
			},
		},
	}

	// Skip path returns AnswerNo.
	if ans := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: PathSkip,
	}); ans.Kind != AnswerNo {
		t.Fatalf("PathSkip = %+v, want AnswerNo", ans)
	}

	// Changed-file mechanical match returns AnswerYes even when 5a says no.
	ans := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          PathFull,
		Rule:          scanRule,
		ChangedFiles:  []string{"internal/auth/key.go"},
		PrimarySignal: SignalNo,
	})
	if ans.Kind != AnswerYes ||
		!strings.Contains(ans.Reason, "internal/auth/key.go") {
		t.Fatalf("path match with 5a=no = %+v, want AnswerYes", ans)
	}

	// Added-line match is case-sensitive literal containment.
	noCaseMatch := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:         PathFull,
		Rule:         scanRule,
		ChangedFiles: []string{"internal/plain/a.go"},
		AddedLines:   []string{`import "OS/EXEC"`, `os.getenv("X")`},
	})
	if noCaseMatch.Kind != AnswerWait {
		t.Fatalf("wrong-case added lines = %+v, want AnswerWait", noCaseMatch)
	}

	lineMatch := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:         PathFull,
		Rule:         scanRule,
		ChangedFiles: []string{"internal/plain/a.go"},
		AddedLines:   []string{`cmd := os.Getenv("HOME")`},
	})
	if lineMatch.Kind != AnswerYes ||
		!strings.Contains(lineMatch.Reason, "os.Getenv") {
		t.Fatalf("added-line match = %+v, want AnswerYes", lineMatch)
	}

	// Missing [questions] (Rule == nil before PR 5) disables ONLY mechanical
	// match; earlier open security finding and 5a yes/unsure still trigger.
	openFinding := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:                PathFull,
		Rule:                nil,
		ChangedFiles:        []string{"internal/auth/key.go"},
		HasOpenSecurityItem: true,
		PrimarySignal:       SignalNo,
	})
	if openFinding.Kind != AnswerYes ||
		!strings.Contains(openFinding.Reason, "open must-change") {
		t.Fatalf("open finding with nil rule = %+v, want AnswerYes", openFinding)
	}

	escalatedUnsure := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          PathFull,
		Rule:          nil,
		PrimarySignal: SignalUnsure,
		PrimaryReason: "touches shell quoting",
	})
	if escalatedUnsure.Kind != AnswerYes ||
		!strings.Contains(escalatedUnsure.Reason, "touches shell quoting") {
		t.Fatalf("5a unsure with nil rule = %+v, want AnswerYes",
			escalatedUnsure)
	}

	// Protected-document path skips mechanical scan but honors 5a escalation
	// (with default reason when PrimaryReason empty) and earlier open items.
	protDocWait := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: PathProtectedDocs,
		Rule: &config.Question{
			YesIf: []config.Rule{{
				Fact: config.FactChangedFiles, Matches: []string{"AGENTS.md"},
			}},
		},
		ChangedFiles: []string{"AGENTS.md"},
	})
	if protDocWait.Kind != AnswerWait {
		t.Fatalf("protected doc should not use mechanical scan: %+v",
			protDocWait)
	}

	protDocYes := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          PathProtectedDocs,
		PrimarySignal: SignalYes,
	})
	if protDocYes.Kind != AnswerYes ||
		!strings.Contains(protDocYes.Reason, "review answered yes") {
		t.Fatalf("protected doc 5a yes = %+v, want AnswerYes", protDocYes)
	}

	// No triggers and 5a answered no -> AnswerNo.
	noneNo := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          PathFull,
		Rule:          scanRule,
		ChangedFiles:  []string{"internal/plain/a.go"},
		PrimarySignal: SignalNo,
	})
	if noneNo.Kind != AnswerNo {
		t.Fatalf("no trigger + 5a no = %+v, want AnswerNo", noneNo)
	}
}
