package check

import (
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestPullRequestLinesDisabled(t *testing.T) {
	files := []report.LinesFile{{Path: "a.go", Added: 5000}}
	for _, limit := range []int{0, -10} {
		got := PullRequestLines(limit, files)
		if got.Limit != limit || got.TotalAdded != 0 ||
			got.Exceeded || len(got.Files) != 0 {
			t.Errorf("PullRequestLines(%d) = %+v, want disabled zero report",
				limit, got)
		}
	}
}

func TestPullRequestLinesThresholdsAndSorting(t *testing.T) {
	input := []report.LinesFile{
		{Path: "z.go", Added: 10},
		{Path: "deleted.go", Added: 0},
		{Path: "negative.go", Added: -3},
		{Path: "a.go", Added: 10},
		{Path: "big.go", Added: 30},
	}
	orig := slices.Clone(input)

	// Exactly at limit passes.
	atLimit := PullRequestLines(50, input)
	wantFiles := []report.LinesFile{
		{Path: "big.go", Added: 30},
		{Path: "a.go", Added: 10},
		{Path: "z.go", Added: 10},
	}
	if atLimit.Exceeded || atLimit.TotalAdded != 50 || atLimit.Limit != 50 ||
		!slices.Equal(atLimit.Files, wantFiles) {
		t.Fatalf("PullRequestLines(50) = %+v, "+
			"want TotalAdded 50 Exceeded false Files %+v", atLimit, wantFiles)
	}
	if !slices.Equal(input, orig) {
		t.Fatalf("PullRequestLines mutated input slice: %+v != %+v",
			input, orig)
	}

	// One line over limit fails.
	over := PullRequestLines(49, input)
	if !over.Exceeded || over.TotalAdded != 50 || over.Limit != 49 ||
		!slices.Equal(over.Files, wantFiles) {
		t.Fatalf("PullRequestLines(49) = %+v, want Exceeded true", over)
	}
}
