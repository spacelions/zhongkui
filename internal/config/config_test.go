package config

import (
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
