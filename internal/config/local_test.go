package config

import (
	"strings"
	"testing"
)

func TestParseLocalDefaultsAndValues(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want int
	}{
		{"nil input", nil, DefaultMaxConcurrentReviews},
		{"empty input", []byte(""), DefaultMaxConcurrentReviews},
		{"whitespace only", []byte("  \n\t\r\n "), DefaultMaxConcurrentReviews},
		{"comments only", []byte("# comment\n"), DefaultMaxConcurrentReviews},
		{"empty reviews table", []byte("[reviews]\n"), DefaultMaxConcurrentReviews},
		{"explicit one", []byte("[reviews]\nmax_concurrent = 1\n"), 1},
		{"explicit four", []byte("[reviews]\nmax_concurrent = 4\n"), 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseLocal(tt.data)
			if err != nil {
				t.Fatalf("ParseLocal(%q): %v", tt.data, err)
			}
			want := LocalConfig{Reviews: LocalReviews{MaxConcurrent: tt.want}}
			if got != want {
				t.Errorf("ParseLocal = %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseLocalErrors(t *testing.T) {
	tests := []struct {
		name string
		data string
		want []string
	}{
		{
			"zero max_concurrent",
			"[reviews]\nmax_concurrent = 0\n",
			[]string{"local config.toml:", "reviews.max_concurrent must be at least 1"},
		},
		{
			"negative max_concurrent",
			"[reviews]\nmax_concurrent = -3\n",
			[]string{"local config.toml:", "reviews.max_concurrent must be at least 1"},
		},
		{
			"unknown top-level table",
			"[other]\nvalue = 1\n",
			[]string{"local config.toml:", "missing table"},
		},
		{
			"unknown key in reviews",
			"[reviews]\nmax_live = 2\n",
			[]string{"local config.toml:", "unknown field"},
		},
		{
			"wrong type",
			"[reviews]\nmax_concurrent = \"four\"\n",
			[]string{"local config.toml:", "cannot decode"},
		},
		{
			"malformed TOML",
			"[reviews]\nmax_concurrent = = 2\n",
			[]string{"local config.toml:", "unexpected character"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseLocal([]byte(tt.data))
			if err == nil {
				t.Fatal("ParseLocal succeeded, want an error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err.Error(), want)
				}
			}
		})
	}
}
