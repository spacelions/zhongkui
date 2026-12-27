package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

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
		{
			"unknown question",
			"[questions.\"other question\"]\nyes_if = []\n",
			[]string{"missing table"},
		},
		{
			"unknown key in question",
			"[questions.\"the security needs a review\"]\nno_if = []\n",
			[]string{"unknown field"},
		},
		{
			"unknown key in yes_if entry",
			"[questions.\"the security needs a review\"]\n" +
				"yes_if = [{ fact = \"added lines\", contains = [\"x\"], " +
				"extra = 1 }]\n",
			[]string{"unknown field"},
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

func TestParseRepoConfigAndQuestions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", Path))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(data, "main")
	if err != nil {
		t.Fatalf("Parse repo config: %v", err)
	}
	if cfg.Roles.Acceptance.Vendor != "gemini" ||
		cfg.Roles.Acceptance.Model != "gemini-4-neon-xhigh" ||
		cfg.Questions.SecurityReview != nil {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}

	// Opt-out (no roles, no questions) parses cleanly.
	minimal, err := Parse([]byte("[protected]\ndocuments = [\"AGENTS.md\"]\n"),
		"main")
	if err != nil || minimal.Roles.Acceptance != (Role{}) ||
		minimal.Questions.SecurityReview != nil {
		t.Fatalf("minimal config = %+v, %v", minimal, err)
	}

	// Full mechanical scan config parses cleanly.
	scanTOML := `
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

[questions."the security needs a review"]
yes_if = [
  { fact = "changed files", matches = [
    ".github/workflows/**", ".zhongkui/**", ".golangci.yml", "analyzers/**",
    ".gitleaks.toml", ".gitleaksignore", "**/.gitattributes", "hk.pkl",
    "flake.nix", "flake.lock", "go.mod", "go.sum",
    "internal/github/**", "internal/git/**", "internal/verdict/**",
    "internal/nix/**", "internal/config/**", "internal/httpapi/**",
    "internal/keychain/**", "internal/linear/**", "internal/auth/**",
    "internal/dashboard/**", "internal/store/**", "internal/launchd/**",
    "internal/daemon/**", "internal/check/protected.go",
    "internal/check/permission.go", "internal/workflow/**",
    "internal/agy/**", "internal/sandbox/**"
  ] },
  { fact = "added lines", contains = [
    "os/exec", "net/http", "os.Getenv", "os.LookupEnv"
  ] }
]
`
	got, err := Parse([]byte(scanTOML), "main")
	if err != nil {
		t.Fatalf("Parse scan config: %v", err)
	}
	q := got.Questions.SecurityReview
	if q == nil || len(q.YesIf) != 2 ||
		q.YesIf[0].Fact != FactChangedFiles ||
		len(q.YesIf[0].Matches) != 30 ||
		q.YesIf[1].Fact != FactAddedLines ||
		!slices.Equal(q.YesIf[1].Contains, []string{
			"os/exec", "net/http", "os.Getenv", "os.LookupEnv",
		}) {
		t.Fatalf("unexpected security question: %+v", q)
	}
}

func TestParseRoleValidation(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{
			"empty acceptance block",
			"[roles.acceptance]\n",
			"roles.acceptance.vendor must be set",
		},
		{
			"acceptance missing model",
			"[roles.acceptance]\nvendor = \"gemini\"\n",
			"roles.acceptance.model must be set",
		},
		{
			"acceptance missing vendor",
			"[roles.acceptance]\nmodel = \"gemini-4-neon-xhigh\"\n",
			"roles.acceptance.vendor must be set",
		},
		{
			"acceptance blank vendor",
			"[roles.acceptance]\nvendor = \" \"\nmodel = \"gemini-2.5\"\n",
			"roles.acceptance.vendor must be set",
		},
		{
			"acceptance space in model",
			"[roles.acceptance]\nvendor = \"gemini\"\nmodel = \"gemini- 1\"\n",
			"roles.acceptance.model must be set",
		},
		{
			"acceptance unsupported vendor",
			"[roles.acceptance]\nvendor = \"claude\"\nmodel = \"sonnet\"\n",
			`roles.acceptance.vendor "claude" is not gemini`,
		},
		{
			"acceptance uppercase vendor",
			"[roles.acceptance]\nvendor = \"Gemini\"\nmodel = \"gemini-2\"\n",
			`roles.acceptance.vendor "Gemini" is not gemini`,
		},
		{
			"acceptance claude model under gemini",
			"[roles.acceptance]\nvendor = \"gemini\"\n" +
				"model = \"claude-sonnet-4\"\n",
			"must be in the gemini- family",
		},
		{
			"acceptance bare gemini prefix",
			"[roles.acceptance]\nvendor = \"gemini\"\nmodel = \"gemini-\"\n",
			"must be in the gemini- family",
		},
		{
			"acceptance gemini-claude spoof",
			"[roles.acceptance]\nvendor = \"gemini\"\n" +
				"model = \"gemini-Claude-4\"\n",
			"must be in the gemini- family",
		},
		{
			"acceptance matches coding vendor",
			"[roles.coding]\nvendor = \"Gemini\"\nmodel = \"gemini-2\"\n" +
				"[roles.acceptance]\nvendor = \"gemini\"\n" +
				"model = \"gemini-4\"\n",
			"roles.acceptance.vendor matches roles.coding.vendor",
		},
		{
			"acceptance matches fixing vendor",
			"[roles.fixing]\nvendor = \"gemini\"\nmodel = \"gemini-2\"\n" +
				"[roles.acceptance]\nvendor = \"gemini\"\n" +
				"model = \"gemini-4\"\n",
			"roles.acceptance.vendor matches roles.fixing.vendor",
		},
		{
			"acceptance matches conflicts vendor",
			"[roles.conflicts]\nvendor = \"gemini\"\nmodel = \"gemini-2\"\n" +
				"[roles.acceptance]\nvendor = \"gemini\"\n" +
				"model = \"gemini-4\"\n",
			"roles.acceptance.vendor matches roles.conflicts.vendor",
		},
		{
			"partial coding role",
			"[roles.coding]\nvendor = \"claude\"\n",
			"roles.coding.model must be set",
		},
		{
			"partial conflicts role",
			"[roles.conflicts]\nmodel = \"opus\"\n",
			"roles.conflicts.vendor must be set",
		},
		{
			"partial rules role",
			"[roles.rules]\nvendor = \"claude\"\n",
			"roles.rules.model must be set",
		},
		{
			"partial fixing role",
			"[roles.fixing]\nstronger_model = \"opus\"\n",
			"roles.fixing.vendor must be set",
		},
		{
			"fixing bad stronger_model",
			"[roles.fixing]\nvendor = \"claude\"\nmodel = \"sonnet\"\n" +
				"stronger_model = \"opus 4\"\n",
			"roles.fixing.stronger_model is bad",
		},
		{
			"fixing negative max_rounds",
			"[roles.fixing]\nvendor = \"claude\"\nmodel = \"sonnet\"\n" +
				"max_rounds = -1\n",
			"roles.fixing.max_rounds must be >= 0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.data), "main")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestParseQuestionValidation(t *testing.T) {
	header := "[questions.\"the security needs a review\"]\n"
	tests := []struct {
		name string
		body string
		want string
	}{
		{"missing yes_if", "", "yes_if must not be empty"},
		{"empty yes_if", "yes_if = []\n", "yes_if must not be empty"},
		{
			"unknown fact",
			`yes_if = [{ fact = "author", matches = ["a"] }]`,
			`unknown yes_if fact "author"`,
		},
		{
			"mixed operators non-empty",
			`yes_if = [{ fact = "changed files", matches = ["a"], ` +
				`contains = ["b"] }]`,
			"cannot mix matches and contains",
		},
		{
			"mixed operators with empty list",
			`yes_if = [{ fact = "changed files", matches = ["a"], ` +
				`contains = [] }]`,
			"cannot mix matches and contains",
		},
		{
			"changed files missing matches",
			`yes_if = [{ fact = "changed files" }]`,
			"changed files requires non-empty matches",
		},
		{
			"changed files empty matches",
			`yes_if = [{ fact = "changed files", matches = [] }]`,
			"changed files requires non-empty matches",
		},
		{
			"changed files using contains",
			`yes_if = [{ fact = "changed files", contains = ["x"] }]`,
			"changed files requires non-empty matches",
		},
		{
			"added lines missing contains",
			`yes_if = [{ fact = "added lines" }]`,
			"added lines requires non-empty contains",
		},
		{
			"added lines empty contains",
			`yes_if = [{ fact = "added lines", contains = [] }]`,
			"added lines requires non-empty contains",
		},
		{
			"added lines using matches",
			`yes_if = [{ fact = "added lines", matches = ["a"] }]`,
			"added lines requires non-empty contains",
		},
		{
			"added lines empty string",
			`yes_if = [{ fact = "added lines", contains = ["os/exec", ""] }]`,
			"contains must not include empty text",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(header+tt.body+"\n"), "main")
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
		body := header + "yes_if = [{ fact = \"changed files\", " +
			"matches = [" + quoteTOML(pat) + "] }]\n"
		_, err := Parse([]byte(body), "main")
		if err == nil || !strings.Contains(err.Error(), "malformed pattern") {
			t.Errorf("pattern %q: Parse = %v, want malformed pattern", pat, err)
		}
	}
}

func quoteTOML(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`, `"`, `\"`, "\n", `\n`, "\x00", `\u0000`, "\x7f", `\u007f`,
	)
	return `"` + r.Replace(s) + `"`
}
