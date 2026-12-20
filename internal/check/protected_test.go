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
				"docs/rules",
			},
		},
		{
			pattern: "**",
			matches: []string{"a", "a/b"},
		},
		{
			pattern: "docs/*.md",
			matches: []string{"docs/brief.md", "docs/.hidden.md"},
			misses:  []string{"docs/rules/README.md", "docs/brief.txt", "docs"},
		},
		{
			pattern: "docs/**/a.md",
			matches: []string{"docs/a.md", "docs/x/a.md", "docs/x/y/a.md"},
			misses:  []string{"docs/x/b.md", "a.md", "docs/x/a.md/b"},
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
			misses:  []string{"a"},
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

func TestProtected(t *testing.T) {
	lists := config.Protected{
		Documents: []string{"AGENTS.md", "docs/**"},
		Files:     []string{".zhongkui/**", "flake.nix"},
	}
	changed := []string{
		".zhongkui/config.toml", "AGENTS.md", "README.md", "docs/a.md",
		"flake.lock", "flake.nix",
	}
	want := []string{
		".zhongkui/config.toml", "AGENTS.md", "docs/a.md", "flake.nix",
	}
	if got := Protected(lists, changed); !slices.Equal(got, want) {
		t.Errorf("Protected = %q, want %q", got, want)
	}
	if got := Protected(lists, []string{"README.md"}); len(got) != 0 {
		t.Errorf("Protected(README.md) = %q, want nothing", got)
	}
	if got := Protected(config.Protected{}, changed); len(got) != 0 {
		t.Errorf("Protected with empty lists = %q, want nothing", got)
	}
}
