package config

import (
	"slices"
	"strings"
	"testing"
)

func TestParseSizeValid(t *testing.T) {
	omitted, err := Parse([]byte("[protected]\ndocuments = []\n"), "main")
	if err != nil {
		t.Fatalf("Parse omitted [size]: %v", err)
	}
	if omitted.Size.MaxAddedLines != 0 || len(omitted.Size.Exclude) != 0 {
		t.Fatalf("omitted Size = %+v, want zero value", omitted.Size)
	}

	limitOnly, err := Parse([]byte("[size]\nmax_added_lines = 1000\n"), "main")
	if err != nil {
		t.Fatalf("Parse limit only: %v", err)
	}
	if limitOnly.Size.MaxAddedLines != 1000 ||
		len(limitOnly.Size.Exclude) != 0 {
		t.Fatalf("limitOnly Size = %+v, want limit 1000 and no exclude",
			limitOnly.Size)
	}

	fullTOML := `
[size]
max_added_lines = 1000
exclude = [
  "**/*_test.go",
  "e2e/**",
  "**/testdata/**",
  "docs/**",
  "*.md",
  "go.sum",
  "flake.lock",
]
`
	got, err := Parse([]byte(fullTOML), "main")
	if err != nil {
		t.Fatalf("Parse full [size]: %v", err)
	}
	wantExclude := []string{
		"**/*_test.go", "e2e/**", "**/testdata/**",
		"docs/**", "*.md", "go.sum", "flake.lock",
	}
	if got.Size.MaxAddedLines != 1000 ||
		!slices.Equal(got.Size.Exclude, wantExclude) {
		t.Fatalf("got Size = %+v, want limit 1000 and %q",
			got.Size, wantExclude)
	}
}

func TestParseSizeErrors(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{
			"empty size table",
			"[size]\n",
			"size.max_added_lines must be at least 1",
		},
		{
			"zero limit",
			"[size]\nmax_added_lines = 0\n",
			"size.max_added_lines must be at least 1",
		},
		{
			"negative limit",
			"[size]\nmax_added_lines = -5\n",
			"size.max_added_lines must be at least 1",
		},
		{
			"exclude without limit",
			"[size]\nexclude = [\"**/*_test.go\"]\n",
			"size.max_added_lines must be at least 1",
		},
		{
			"exclude with zero limit",
			"[size]\nmax_added_lines = 0\nexclude = [\"**/*_test.go\"]\n",
			"size.max_added_lines must be at least 1",
		},
		{
			"unknown key in size",
			"[size]\nmax_added_lines = 100\nmax_lines = 200\n",
			"unknown field",
		},
		{
			"wrong type for max_added_lines",
			"[size]\nmax_added_lines = \"100\"\n",
			"cannot decode",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.data), "origin/main")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse = %v, want %q", err, tt.want)
			}
		})
	}

	malformed := []string{
		"", "   ", "/abs/path", "dir/", "a//b", ".", "..",
		"./a", "../a", "a/../b", `a\b`, "a?.go", "a[bc].go", "a].go",
		"a{b,c}.go", "a}.go", "**.go", "a/**.go",
		"***", "a**b", "a\nb", "a\x00b", "a\x7fb",
	}
	for _, pat := range malformed {
		body := "[size]\nmax_added_lines = 100\nexclude = [" +
			quoteTOML(pat) + "]\n"
		_, err := Parse([]byte(body), "main")
		if err == nil ||
			!strings.Contains(err.Error(), "size.exclude has malformed pattern") {
			t.Errorf("pattern %q: Parse = %v, want malformed pattern", pat, err)
		}
	}
}
