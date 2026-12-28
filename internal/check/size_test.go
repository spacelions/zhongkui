package check

import (
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestSizeDisabled(t *testing.T) {
	files := []report.SizeFile{{Path: "a.go", Added: 5000}}
	for _, limit := range []int{0, -10} {
		got := Size(limit, files)
		if got.Limit != limit || got.TotalAdded != 0 ||
			got.Exceeded || len(got.Files) != 0 {
			t.Errorf("Size(%d) = %+v, want disabled zero report", limit, got)
		}
	}
}

func TestSizeThresholdsAndSorting(t *testing.T) {
	input := []report.SizeFile{
		{Path: "z.go", Added: 10},
		{Path: "deleted.go", Added: 0},
		{Path: "negative.go", Added: -3},
		{Path: "a.go", Added: 10},
		{Path: "big.go", Added: 30},
	}
	orig := slices.Clone(input)

	// Exactly at limit passes.
	atLimit := Size(50, input)
	wantFiles := []report.SizeFile{
		{Path: "big.go", Added: 30},
		{Path: "a.go", Added: 10},
		{Path: "z.go", Added: 10},
	}
	if atLimit.Exceeded || atLimit.TotalAdded != 50 || atLimit.Limit != 50 ||
		!slices.Equal(atLimit.Files, wantFiles) {
		t.Fatalf("Size(50) = %+v, want TotalAdded 50 Exceeded false Files %+v",
			atLimit, wantFiles)
	}
	if !slices.Equal(input, orig) {
		t.Fatalf("Size mutated input slice: %+v != %+v", input, orig)
	}

	// One line over limit fails.
	over := Size(49, input)
	if !over.Exceeded || over.TotalAdded != 50 || over.Limit != 49 ||
		!slices.Equal(over.Files, wantFiles) {
		t.Fatalf("Size(49) = %+v, want Exceeded true", over)
	}
}
