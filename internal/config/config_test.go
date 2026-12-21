package config

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestParseOwnSettings checks that this repository's own settings use only
// keys that Config defines.
func TestParseOwnSettings(t *testing.T) {
	data, err := os.ReadFile("../../" + Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(data, "HEAD"); err != nil {
		t.Errorf("Parse(%s): %v", Path, err)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		data string
		want []string
	}{
		{
			"invalid TOML", "[coverage]\nthreshold = = 100\n",
			[]string{"2| threshold = = 100", "~ unexpected character"},
		},
		{
			"unknown key", "[coverage]\nthresholds = 100\n",
			[]string{"2| thresholds = 100", "~~~~~~~~~~ unknown field"},
		},
		{
			"key of another role", "[roles.coding]\nmax_rounds = 3\n",
			[]string{"2| max_rounds = 3", "unknown field"},
		},
		{
			"wrong type", "[coverage]\nthreshold = \"high\"\n",
			[]string{`2| threshold = "high"`, "cannot decode"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.data), "origin/main")
			if err == nil {
				t.Fatal("Parse succeeded, want an error")
			}
			// The first line names the file and the commit.
			first, _, _ := strings.Cut(err.Error(), "\n")
			if first != ".zhongkui/config.toml on origin/main:" {
				t.Errorf("error starts with %q, want the file and the commit",
					first)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not contain %q:\n%v", want, err)
				}
			}
		})
	}
}

func TestParts(t *testing.T) {
	want := []string{"build", "lint", "test", "security"}
	if got := Parts(); !slices.Equal(got, want) {
		t.Errorf("Parts = %q, want %q", got, want)
	}
}

func TestDeclared(t *testing.T) {
	cmds := Commands{
		Build:    "go build ./...",
		Lint:     "golangci-lint run ./...",
		Test:     "go test ./...",
		Security: []string{"gitleaks git", "", "govulncheck ./..."},
	}
	tests := []struct {
		cmds Commands
		part string
		want []string
	}{
		{cmds, "build", []string{"go build ./..."}},
		{cmds, "lint", []string{"golangci-lint run ./..."}},
		{cmds, "test", []string{"go test ./..."}},
		// In the order listed, without the empty one.
		{cmds, "security", []string{"gitleaks git", "govulncheck ./..."}},
		{cmds, "deploy", nil},
		{cmds, "", nil},
		// Missing or empty declares nothing.
		{Commands{}, "build", nil},
		{Commands{Lint: ""}, "lint", nil},
		{Commands{Security: []string{"", ""}}, "security", nil},
	}
	for _, tt := range tests {
		if got := tt.cmds.Declared(tt.part); !slices.Equal(got, tt.want) {
			t.Errorf("Declared(%q) = %q, want %q", tt.part, got, tt.want)
		}
	}
	// Declared leaves the settings as they were.
	want := []string{"gitleaks git", "", "govulncheck ./..."}
	if !slices.Equal(cmds.Security, want) {
		t.Errorf("Declared changed Security to %q", cmds.Security)
	}
}
