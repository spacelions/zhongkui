package config

import (
	"slices"
	"strings"
	"testing"
)

func TestParsePullRequestValid(t *testing.T) {
	omitted, err := Parse([]byte("[protected]\ndocuments = []\n"), "main")
	if err != nil {
		t.Fatalf("Parse omitted [pull_request]: %v", err)
	}
	if omitted.PullRequest.MaxAddedLines != 0 ||
		len(omitted.ProductCode.Exclude) != 0 {
		t.Fatalf("omitted PullRequest = %+v, ProductCode = %+v, want zero",
			omitted.PullRequest, omitted.ProductCode)
	}

	limitOnly, err := Parse(
		[]byte("[pull_request]\nmax_added_lines = 1000\n"), "main",
	)
	if err != nil {
		t.Fatalf("Parse limit only: %v", err)
	}
	if limitOnly.PullRequest.MaxAddedLines != 1000 ||
		len(limitOnly.ProductCode.Exclude) != 0 {
		t.Fatalf("limitOnly PullRequest = %+v, ProductCode = %+v, "+
			"want limit 1000 and no exclude",
			limitOnly.PullRequest, limitOnly.ProductCode)
	}

	fullTOML := `
[pull_request]
max_added_lines = 1000

[product_code]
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
		t.Fatalf("Parse full limit: %v", err)
	}
	wantExclude := []string{
		"**/*_test.go", "e2e/**", "**/testdata/**",
		"docs/**", "*.md", "go.sum", "flake.lock",
	}
	if got.PullRequest.MaxAddedLines != 1000 ||
		!slices.Equal(got.ProductCode.Exclude, wantExclude) {
		t.Fatalf("got PullRequest = %+v, ProductCode = %+v, "+
			"want limit 1000 and %q",
			got.PullRequest, got.ProductCode, wantExclude)
	}
}

func TestParsePullRequestErrors(t *testing.T) {
	const (
		noLines = "pull_request.max_added_lines must be at least 1"
		exclude = "[product_code]\nexclude = [\"**/*_test.go\"]\n"
	)
	tests := []struct {
		name string
		data string
		want string
	}{
		{"empty pull_request table", "[pull_request]\n", noLines},
		{"zero limit", "[pull_request]\nmax_added_lines = 0\n", noLines},
		{"negative limit", "[pull_request]\nmax_added_lines = -5\n", noLines},
		{"exclude without limit", "[pull_request]\n" + exclude, noLines},
		{
			"exclude with zero limit",
			"[pull_request]\nmax_added_lines = 0\n" + exclude,
			noLines,
		},
		{
			"unknown key in pull_request",
			"[pull_request]\nmax_added_lines = 100\nmax_lines = 200\n",
			"unknown field",
		},
		{
			"wrong type for max_added_lines",
			"[pull_request]\nmax_added_lines = \"100\"\n",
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
		body := "[pull_request]\nmax_added_lines = 100\n" +
			"[product_code]\nexclude = [" + quoteTOML(pat) + "]\n"
		_, err := Parse([]byte(body), "main")
		if err == nil || !strings.Contains(
			err.Error(), "product_code.exclude has malformed pattern",
		) {
			t.Errorf("pattern %q: Parse = %v, want malformed pattern", pat, err)
		}
	}
}
