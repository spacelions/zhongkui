package config

import (
	"slices"
	"strings"
	"testing"
)

func TestParseLimitsValid(t *testing.T) {
	exclude := []string{"**/*_test.go", "docs/**", "*.md"}
	const (
		pullRequest = "[pull_request]\nmax_added_lines = 1000\n"
		folder      = "[folder]\nmax_product_files = 8\n"
		productCode = "[product_code]\n" +
			"exclude = [\"**/*_test.go\", \"docs/**\", \"*.md\"]\n"
	)
	for _, tt := range []struct {
		name, data    string
		lines, files  int
		leftOut, size []string
	}{
		{name: "no table", data: "[protected]\ndocuments = []\n"},
		{
			name: "every table", data: pullRequest + folder + productCode,
			lines: 1000, files: 8, leftOut: exclude, size: exclude,
		},
		{
			name: "no [pull_request]", data: folder + productCode,
			files: 8, leftOut: exclude, size: exclude,
		},
		{
			name: "no [folder]", data: pullRequest + productCode,
			lines: 1000, leftOut: exclude, size: exclude,
		},
		{
			name: "no [product_code]", data: pullRequest + folder,
			lines: 1000, files: 8,
		},
		{name: "[pull_request] alone", data: pullRequest, lines: 1000},
		{name: "[folder] alone", data: folder, files: 8},
		{
			name: "[product_code] alone", data: productCode,
			leftOut: exclude, size: exclude,
		},
		{name: "empty [product_code]", data: "[product_code]\n"},
		{
			name: "limits of one",
			data: "[pull_request]\nmax_added_lines = 1\n" +
				"[folder]\nmax_product_files = 1\n",
			lines: 1, files: 1,
		},
		{
			name: "[size] still sets the limit on a pull request",
			data: "[size]\nmax_added_lines = 1000\n" +
				"exclude = [\"**/*_test.go\", \"docs/**\", \"*.md\"]\n",
			lines: 1000, size: exclude,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.data), "main")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got.Size.MaxAddedLines != tt.lines ||
				got.Folder.MaxProductFiles != tt.files ||
				!slices.Equal(got.ProductCode.Exclude, tt.leftOut) ||
				!slices.Equal(got.Size.Exclude, tt.size) {
				t.Errorf("Size = %+v, Folder = %+v, ProductCode = %+v",
					got.Size, got.Folder, got.ProductCode)
			}
		})
	}
}

func TestParseLimitsErrors(t *testing.T) {
	const (
		noLines = "pull_request.max_added_lines must be at least 1"
		noFiles = "folder.max_product_files must be at least 1"
		mixed   = "[size] cannot be set together with " +
			"[pull_request], [folder] or [product_code]"
		size = "[size]\nmax_added_lines = 100\n"
		bad  = "[product_code]\nexclude = [\"a?.go\"]\n"
		// The pattern is quoted as it was read.
		malformed = `product_code.exclude has malformed pattern "a?.go"`
	)
	for _, tt := range []struct{ name, data, want string }{
		{"empty [pull_request]", "[pull_request]\n", noLines},
		{"zero lines", "[pull_request]\nmax_added_lines = 0\n", noLines},
		{"negative lines", "[pull_request]\nmax_added_lines = -5\n", noLines},
		{"empty [folder]", "[folder]\n", noFiles},
		{"zero files", "[folder]\nmax_product_files = 0\n", noFiles},
		{"negative files", "[folder]\nmax_product_files = -1\n", noFiles},
		{"malformed, with neither limit", bad, malformed},
		{
			"malformed, with both limits",
			"[pull_request]\nmax_added_lines = 1\n" +
				"[folder]\nmax_product_files = 1\n" + bad,
			malformed,
		},
		{"[size] with [pull_request]", size + "[pull_request]\n", mixed},
		{"[size] with [folder]", size + "[folder]\n", mixed},
		{"[size] with [product_code]", size + "[product_code]\n", mixed},
		{
			"bad [size] beside a new table",
			"[size]\n[folder]\nmax_product_files = 8\n", mixed,
		},
		{
			"exclude under [pull_request]",
			"[pull_request]\nmax_added_lines = 1\nexclude = []\n",
			"unknown field",
		},
		{
			"unknown key in [folder]",
			"[folder]\nmax_product_files = 1\nmax_files = 2\n",
			"unknown field",
		},
		{
			"unknown key in [product_code]",
			"[product_code]\ninclude = []\n", "unknown field",
		},
		{
			"wrong type for max_product_files",
			"[folder]\nmax_product_files = \"8\"\n", "cannot decode",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.data), "origin/main")
			if err == nil || !strings.Contains(err.Error(), tt.want) ||
				!strings.HasPrefix(err.Error(),
					".zhongkui/config.toml on origin/main:\n") {
				t.Errorf("Parse = %v, want %q", err, tt.want)
			}
		})
	}
}
