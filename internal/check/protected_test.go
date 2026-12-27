package check

import (
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
)

func TestProtectedPatterns(t *testing.T) {
	tests := []struct {
		pattern string
		matches []string
		misses  []string
	}{
		{
			pattern: "docs/rules/**",
			matches: []string{"docs/rules/README.md", "docs/rules/a/b.md"},
			misses: []string{
				"docs/rules-old/a.md", "docs/rules.md", "a/docs/rules/b.md",
			},
		},
		{
			pattern: "**",
			matches: []string{"a", "a/b"},
		},
		{
			pattern: "docs/*.md",
			matches: []string{"docs/brief.md", "docs/.hidden.md"},
			misses:  []string{"docs/rules/README.md", "docs/brief.txt"},
		},
		{
			pattern: "docs/**/a.md",
			matches: []string{"docs/a.md", "docs/x/a.md", "docs/x/y/a.md"},
			misses:  []string{"docs/x/b.md", "a.md"},
		},
		{
			pattern: "docs/brief.md",
			matches: []string{"docs/brief.md"},
			misses:  []string{"docs/brief.md.bak", "docs/brief", "x/docs/brief.md"},
		},
		{
			pattern: "**/a.md",
			matches: []string{"a.md", "x/y/a.md"},
			misses:  []string{"x/b.md"},
		},
		{
			pattern: "a/**/**/b",
			matches: []string{"a/b", "a/x/b", "a/x/y/z/b"},
			misses:  []string{"a/x/c"},
		},
		{
			pattern: "a/**/**",
			matches: []string{"a/x", "a/x/y"},
			misses:  []string{"b"},
		},
		// Each `*` in a segment takes any run of characters, none included,
		// and the parts around them keep their order without overlapping.
		{
			pattern: "a*b*c",
			matches: []string{"abc", "axbyc", "abbc", "abcbc", "a*b*c"},
			misses: []string{
				"ac", "axc", "acb", "ab", "bc", "abcd", "xabc", "a/b/c",
			},
		},
		{
			pattern: "a*b*bc",
			matches: []string{"abbc", "abxbc"},
			misses:  []string{"abc"},
		},
		{
			pattern: "a*a",
			matches: []string{"aa", "aba"},
			misses:  []string{"a", "ab"},
		},
		{
			pattern: "*",
			matches: []string{"a", ".hidden", "a/b"},
		},
		// Only `*` is a wildcard: what path.Match would read as a class, a
		// single-character wildcard or an escape matches itself.
		{
			pattern: "docs/[draft]?.md",
			matches: []string{"docs/[draft]?.md"},
			misses:  []string{"docs/d.md", "docs/[draft]x.md"},
		},
		{
			pattern: `docs/[unclosed`,
			matches: []string{`docs/[unclosed`},
		},
		{
			pattern: `a\*`,
			matches: []string{`a\`, `a\b`},
			misses:  []string{`a*`, "ab"},
		},
	}
	for _, tt := range tests {
		lists := config.Protected{Files: []string{tt.pattern}}
		for _, name := range tt.matches {
			if got := Protected(lists, []string{name}); len(got) != 1 {
				t.Errorf("%q does not match %q", tt.pattern, name)
			}
		}
		for _, name := range tt.misses {
			if got := Protected(lists, []string{name}); len(got) != 0 {
				t.Errorf("%q matches %q", tt.pattern, name)
			}
		}
	}
}

// Names that a Mac takes for the same file match, whichever side holds the
// capital or the special letter.
func TestProtectedFolds(t *testing.T) {
	tests := []struct {
		pattern string
		matches []string
		misses  []string
	}{
		// The 11 letters a Mac reads as plain ones, one by one.
		{pattern: "s", matches: []string{"\u017f"}},
		{pattern: "k", matches: []string{"\u212a"}},
		{pattern: "ss", matches: []string{"\u00df", "\u1e9e"}},
		{pattern: "ff", matches: []string{"\ufb00"}},
		{pattern: "fi", matches: []string{"\ufb01"}},
		{pattern: "fl", matches: []string{"\ufb02"}},
		{pattern: "ffi", matches: []string{"\ufb03"}},
		{pattern: "ffl", matches: []string{"\ufb04"}},
		{pattern: "st", matches: []string{"\ufb05", "\ufb06"}},
		// Letter case, in both directions.
		{pattern: "az.md", matches: []string{"AZ.MD", "Az.Md"}},
		{pattern: "AZ.MD", matches: []string{"az.md"}},
		{pattern: "Docs/**", matches: []string{"dOCS/a"}},
		// A letter that stands for several can cross a `*`, and `**`.
		{pattern: "f*.txt", matches: []string{"\ufb02ag.txt"}},
		{pattern: "*s.md", matches: []string{"\u00df.md"}},
		{
			pattern: "**/WORKFLOW/**/*.MD",
			matches: []string{"docs/work\ufb02ow/a/readme.md"},
		},
		// Names a Mac keeps apart: a dotless i, a dotted capital I, a
		// fullwidth a, and bytes that are not UTF-8.
		{pattern: "i", misses: []string{"\u0131", "\u0130"}},
		{pattern: "a", misses: []string{"\uff41"}},
		{pattern: "a\ufffd", misses: []string{"a\xff"}},
	}
	for _, tt := range tests {
		lists := config.Protected{Files: []string{tt.pattern}}
		for _, name := range tt.matches {
			if got := Protected(lists, []string{name}); len(got) != 1 {
				t.Errorf("%q does not match %q", tt.pattern, name)
			}
		}
		for _, name := range tt.misses {
			if got := Protected(lists, []string{name}); len(got) != 0 {
				t.Errorf("%q matches %q", tt.pattern, name)
			}
		}
	}
}

// A path under one that a pattern matches would turn that file into a folder,
// and a path named like a folder on the way to it would replace the folder.
func TestProtectedCollisions(t *testing.T) {
	tests := []struct {
		pattern string
		matches []string
		misses  []string
	}{
		{
			pattern: "AGENTS.md",
			matches: []string{"agents.md/x", "AGENTS.md/x/y"},
			misses:  []string{"x/agents.md/y", "agents.md.bak/x"},
		},
		{pattern: "flake.nix", matches: []string{"\ufb02ake.nix/x"}},
		{
			pattern: "**/.gitattributes",
			matches: []string{"sub/.GITATTRIBUTES/x", ".gitattributes/x"},
			misses:  []string{"sub"},
		},
		{pattern: "docs/**/a.md", matches: []string{"DOCS", "docs/x/a.md/b"}},
		{
			pattern: "docs/rules/**",
			matches: []string{"docs", "DOCS", "doc\u017f", "DOCS/RULES"},
			misses:  []string{"rules", "docs/other", "DOCS/RULES-OLD/A.MD"},
		},
		{
			pattern: ".zhongkui/**",
			matches: []string{".ZHONGKUI", ".zhong\u212aui"},
		},
		{
			pattern: "docs/workflow/**",
			matches: []string{"docs/work\ufb02ow"},
		},
		{
			pattern: "docs/*.md",
			matches: []string{"DOCS", "DOCS/done.MD/x"},
			misses:  []string{"DOCS/SUB/BRIEF.MD", "docs/rules"},
		},
		{
			pattern: "src/**/a.go",
			matches: []string{"SRC"},
			misses:  []string{"src/x"},
		},
		{
			pattern: "a/*/b",
			matches: []string{"a", "a/x"},
			misses:  []string{"b", "a/x/c"},
		},
	}
	for _, tt := range tests {
		lists := config.Protected{Files: []string{tt.pattern}}
		for _, name := range tt.matches {
			if got := Protected(lists, []string{name}); len(got) != 1 {
				t.Errorf("%q does not match %q", tt.pattern, name)
			}
		}
		for _, name := range tt.misses {
			if got := Protected(lists, []string{name}); len(got) != 0 {
				t.Errorf("%q matches %q", tt.pattern, name)
			}
		}
	}
}

func TestSharedPathMatcher(t *testing.T) {
	if !MatchesPath("internal/workflow/**", "internal/workflow/next.go") {
		t.Error("MatchesPath missed nested file")
	}
	if !MatchesPath(".zhongkui/**", ".ZHONGKUI") {
		t.Error("MatchesPath missed folded directory collision")
	}
	if MatchesPath("internal/workflow/**", "internal/cli/cli.go") {
		t.Error("MatchesPath matched unrelated path")
	}
	patterns := []string{
		"internal/workflow/**",
		"internal/check/protected.go",
		"**/.gitattributes",
	}
	changed := []string{
		"README.md",
		"sub/.GITATTRIBUTES",
		"internal/workflow/steps.go",
		"internal/check/protected.go",
	}
	want := []string{
		"sub/.GITATTRIBUTES",
		"internal/workflow/steps.go",
		"internal/check/protected.go",
	}
	if got := MatchingPaths(patterns, changed); !slices.Equal(got, want) {
		t.Errorf("MatchingPaths = %q, want %q", got, want)
	}
	if got := MatchingPaths(nil, changed); len(got) != 0 {
		t.Errorf("MatchingPaths(nil) = %q, want empty", got)
	}
}
