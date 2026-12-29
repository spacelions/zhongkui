package config

import (
	"slices"
	"strings"
	"testing"
)

func TestParseCoverage(t *testing.T) {
	got, err := Parse([]byte(`
[coverage]
threshold = 95
exclude = ["./cmd/zk", "./internal/testutil/...", ".", "./..."]

[coverage.overrides]
"./b/..." = 0
"./a/..." = 100
"./a" = 99
"." = 1
"./..." = 2
`), "main")
	if err != nil {
		t.Fatal(err)
	}
	c := got.Coverage
	if c.Threshold == nil || *c.Threshold != 95 {
		t.Errorf("Threshold = %v, want 95", c.Threshold)
	}
	exclude := []Area{
		{Name: "./cmd/zk", Folder: "cmd/zk/"},
		{
			Name: "./internal/testutil/...", Folder: "internal/testutil/",
			Below: true,
		},
		{Name: "."},
		{Name: "./...", Below: true},
	}
	if !slices.Equal(c.Exclude, exclude) {
		t.Errorf("Exclude = %+v, want %+v", c.Exclude, exclude)
	}
	// By name, whatever the order in the file.
	overrides := []Override{
		{Area{Name: "."}, 1},
		{Area{Name: "./...", Below: true}, 2},
		{Area{Name: "./a", Folder: "a/"}, 99},
		{Area{Name: "./a/...", Folder: "a/", Below: true}, 100},
		{Area{Name: "./b/...", Folder: "b/", Below: true}, 0},
	}
	if !slices.Equal(c.Overrides, overrides) {
		t.Errorf("Overrides = %+v, want %+v", c.Overrides, overrides)
	}
}

// A threshold that is not set is not the threshold 0.
func TestParseCoverageThresholdNotSet(t *testing.T) {
	for _, data := range []string{
		"", "[coverage]\n", "[coverage.overrides]\n\"./a\" = 100\n",
	} {
		got, err := Parse([]byte(data), "main")
		if err != nil || got.Coverage.Threshold != nil {
			t.Errorf("Parse(%q) = %+v, %v; want no threshold",
				data, got.Coverage, err)
		}
	}
	for _, data := range []string{
		"[coverage]\nthreshold = 0\n", "[coverage]\nthreshold = 100\n",
	} {
		got, err := Parse([]byte(data), "main")
		if err != nil || got.Coverage.Threshold == nil {
			t.Errorf("Parse(%q) = %+v, %v; want a threshold",
				data, got.Coverage, err)
		}
	}
}

func TestParseCoverageErrors(t *testing.T) {
	const overrides = "[coverage.overrides]\n"
	for _, tt := range []struct{ data, want string }{
		{
			"[coverage]\nthreshold = -1\n",
			"coverage.threshold must be from 0 to 100, not -1",
		},
		{
			"[coverage]\nthreshold = 101\n",
			"coverage.threshold must be from 0 to 100, not 101",
		},
		{"[coverage]\nthreshold = 95.5\n", "2| threshold = 95.5\n"},
		{"[coverage]\nthreshold = 95.0\n", "2| threshold = 95.0\n"},
		{
			overrides + "\"./a/...\" = 101\n",
			`coverage.overrides."./a/..." must be from 0 to 100, not 101`,
		},
		{
			overrides + "\"./a\" = -1\n",
			`coverage.overrides."./a" must be from 0 to 100, not -1`,
		},
		{overrides + "\"./a\" = 99.5\n", "2| \"./a\" = 99.5\n"},
		// The same key, however it is quoted.
		{
			overrides + "\"./a\" = 1\n'./a' = 2\n",
			"3| './a' = 2\n | ~~~~~ key ./a is already defined",
		},
		{
			"[coverage.override]\n\"./a\" = 100\n",
			"1| [coverage.override]\n |  ~~~~~~~~~~~~~~~~~ missing table",
		},
		{"[coverage]\nexcludes = []\n", "unknown field"},
	} {
		_, err := Parse([]byte(tt.data), "origin/main")
		if err == nil || !strings.Contains(err.Error(), tt.want) ||
			!strings.HasPrefix(err.Error(),
				".zhongkui/config.toml on origin/main:\n") {
			t.Errorf("Parse(%q) = %v, want %q", tt.data, err, tt.want)
		}
	}
}

// Only ., ./..., ./folder and ./folder/... name a folder, in both lists.
func TestParseCoverageMalformedFolders(t *testing.T) {
	for _, entry := range []string{
		"", " ", "...", "/...", "a", "a/...", "internal/a", "/a", "./", ".//",
		"./a/", "./a//b", "./../a", "../a", "./a/../b", "././a", "./.",
		"./a/*", "./*", "./**", "./a/**/b", "./a...", "./...a", "./a/.../b",
		"./.../...", "./a/.../...", "./a?", "./[a]", "./{a,b}", `./a\b`,
		"./a\tb", "github.com/spacelions/zhongkui/internal/a",
	} {
		quoted := `"` + strings.NewReplacer(`\`, `\\`, "\t", `\t`).
			Replace(entry) + `"`
		for setting, data := range map[string]string{
			"coverage.exclude":   "[coverage]\nexclude = [" + quoted + "]\n",
			"coverage.overrides": "[coverage.overrides]\n" + quoted + " = 100\n",
		} {
			_, err := Parse([]byte(data), "main")
			want := ".zhongkui/config.toml on main:\n" + setting +
				" has malformed folder " + quoted +
				": write ., ./..., ./folder/... or ./folder"
			if err == nil || err.Error() != want {
				t.Errorf("Parse(%q) = %v, want %q", data, err, want)
			}
		}
	}
}
