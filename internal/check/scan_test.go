package check

import (
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
)

func TestClassifyChanges(t *testing.T) {
	protected := config.Protected{
		Documents: []string{"AGENTS.md", "docs/workflow/**"},
		Files:     []string{".zhongkui/**", "**/.gitattributes", "flake.nix"},
	}
	tests := []struct {
		name      string
		protected config.Protected
		changed   []string
		want      ChangeScope
	}{
		{
			name:      "empty changed list takes full scope",
			protected: protected,
			changed:   nil,
			want:      ScopeFull,
		},
		{
			name:      "unprotected docs only skips with Mac folding",
			protected: protected,
			changed:   []string{"readme.md", "DOCS/notes/guide.md"},
			want:      ScopeSkip,
		},
		{
			name:      "protected workflow doc with ligature uses protected docs",
			protected: protected,
			changed:   []string{"docs/work\ufb02ow/README.md"},
			want:      ScopeProtectedDocs,
		},
		{
			name:      "AGENTS.md skips when unprotected in another repo",
			protected: config.Protected{},
			changed:   []string{"AGENTS.md"},
			want:      ScopeSkip,
		},
		{
			name:      "protected documents only uses protected-document scope",
			protected: protected,
			changed:   []string{"AGENTS.md", "docs/workflow/README.md"},
			want:      ScopeProtectedDocs,
		},
		{
			name:      "protected non-document under docs/workflow forces full",
			protected: protected,
			changed:   []string{"docs/workflow/.gitattributes"},
			want:      ScopeFull,
		},
		{
			name:      "mix of protected doc and unprotected doc takes full",
			protected: protected,
			changed:   []string{"AGENTS.md", "README.md"},
			want:      ScopeFull,
		},
		{
			name:      "code change takes full scope",
			protected: protected,
			changed:   []string{"internal/workflow/next.go"},
			want:      ScopeFull,
		},
		{
			name:      "protected non-document file always takes full",
			protected: protected,
			changed:   []string{"flake.nix"},
			want:      ScopeFull,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyChanges(tc.protected, tc.changed); got != tc.want {
				t.Errorf("ClassifyChanges = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMatchesQuestionRule(t *testing.T) {
	pathRule := config.Rule{
		Fact:    config.FactChangedFiles,
		Matches: []string{"internal/auth/**", ".zhongkui/**"},
	}
	lineRule := config.Rule{
		Fact:     config.FactAddedLines,
		Contains: []string{"os/exec", "os.Getenv"},
	}

	if !MatchesQuestionRule(pathRule, []string{"internal/auth/key.go"}, nil) {
		t.Fatal("expected path rule to match internal/auth/key.go")
	}
	if MatchesQuestionRule(pathRule, []string{"internal/plain/a.go"}, nil) {
		t.Fatal("unexpected path rule match on internal/plain/a.go")
	}
	if why, ok := QuestionRuleMatch(
		pathRule, []string{"internal/auth/key.go"}, nil,
	); !ok || !strings.Contains(why, "internal/auth/key.go") {
		t.Fatalf("QuestionRuleMatch(path) = (%q, %v)", why, ok)
	}

	if MatchesQuestionRule(
		lineRule, nil, []string{`import "OS/EXEC"`, `os.getenv("X")`},
	) {
		t.Fatal("added lines match must be case-sensitive")
	}
	if !MatchesQuestionRule(lineRule, nil, []string{`os.Getenv("HOME")`}) {
		t.Fatal("expected added lines rule to match os.Getenv")
	}
	if why, ok := QuestionRuleMatch(
		lineRule, nil, []string{`os.Getenv("HOME")`},
	); !ok || !strings.Contains(why, "os.Getenv") {
		t.Fatalf("QuestionRuleMatch(line) = (%q, %v)", why, ok)
	}

	unknownRule := config.Rule{Fact: "other"}
	if MatchesQuestionRule(
		unknownRule, []string{"internal/auth/key.go"}, []string{"os/exec"},
	) {
		t.Fatal("unknown rule fact must not match")
	}
}
