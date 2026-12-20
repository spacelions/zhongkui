package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	data := `
[commands]
build = "go build ./..."
lint = "golangci-lint run ./..."
test = "go test ./..."
security = ["gitleaks git", "govulncheck ./..."]

[coverage]
threshold = 100
exclude = ["./cmd/zk"]

[protected]
documents = ["AGENTS.md"]
files = [".zhongkui/**"]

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
	want := Config{
		Commands: Commands{
			Build:    "go build ./...",
			Lint:     "golangci-lint run ./...",
			Test:     "go test ./...",
			Security: []string{"gitleaks git", "govulncheck ./..."},
		},
		Coverage: Coverage{Threshold: 100, Exclude: []string{"./cmd/zk"}},
		Protected: Protected{
			Documents: []string{"AGENTS.md"},
			Files:     []string{".zhongkui/**"},
		},
		Roles: Roles{
			Coding: Role{Vendor: "claude", Model: "sonnet"},
			Fixing: FixingRole{
				Vendor: "claude", Model: "sonnet",
				StrongerModel: "opus", MaxRounds: 3,
			},
			Conflicts:  Role{Vendor: "claude", Model: "opus"},
			Acceptance: Role{Vendor: "gemini", Model: "gemini-4-neon-xhigh"},
			Rules:      Role{Vendor: "claude", Model: "opus"},
		},
	}
	got, err := Parse([]byte(data))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%+v\nwant\n%+v", got, want)
	}
}

// TestParseOwnSettings checks that this repository's own settings use only
// keys that Config defines.
func TestParseOwnSettings(t *testing.T) {
	data, err := os.ReadFile("../../" + Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(data); err != nil {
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
			_, err := Parse([]byte(tt.data))
			if err == nil {
				t.Fatal("Parse succeeded, want an error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not contain %q:\n%v", want, err)
				}
			}
		})
	}
}
