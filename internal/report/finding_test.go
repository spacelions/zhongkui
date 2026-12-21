package report

import (
	"slices"
	"testing"
)

func TestSorted(t *testing.T) {
	// Each pair is in order. Comparing the fields in another order, or the
	// numbers as strings, would swap it.
	tests := []struct {
		name          string
		first, second Finding
	}{
		{
			"file before line",
			Finding{File: "a.go", Line: 12},
			Finding{File: "b/b.go", Line: 9},
		},
		{
			"line as a number",
			Finding{File: "a.go", Line: 9},
			Finding{File: "a.go", Line: 12},
		},
		{
			"line before column",
			Finding{File: "a.go", Line: 9, Column: 18},
			Finding{File: "a.go", Line: 12, Column: 1},
		},
		{
			"column as a number",
			Finding{File: "a.go", Line: 3, Column: 2},
			Finding{File: "a.go", Line: 3, Column: 10},
		},
		{
			"no column first",
			Finding{File: "a.go", Line: 3},
			Finding{File: "a.go", Line: 3, Column: 1},
		},
		{
			"column before rule",
			Finding{File: "a.go", Line: 3, Column: 2, Rule: "noctx"},
			Finding{File: "a.go", Line: 3, Column: 10, Rule: "lll"},
		},
		{
			"rule before message",
			Finding{
				File: "a.go", Line: 3, Column: 2, Rule: "depguard",
				Message: "import 'os/exec' is not allowed",
			},
			Finding{
				File: "a.go", Line: 3, Column: 2, Rule: "lll",
				Message: "The line is 95 characters long",
			},
		},
		{
			"message last",
			Finding{
				File: "a.go", Line: 3, Column: 2, Rule: "depguard",
				Message: "import 'os/exec' is not allowed from list 'a'",
			},
			Finding{
				File: "a.go", Line: 3, Column: 2, Rule: "depguard",
				Message: "import 'os/exec' is not allowed from list 'b'",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := []Finding{tt.first, tt.second}
			for _, in := range [][]Finding{
				{tt.second, tt.first}, {tt.first, tt.second},
			} {
				if got := sorted(in); !slices.Equal(got, want) {
					t.Errorf("sorted(%v) = %v, want %v", in, got, want)
				}
			}
		})
	}
}

func TestSortedKeepsEveryFinding(t *testing.T) {
	a := Finding{Rule: "lll", File: "a.go", Line: 1, Column: 1, Message: "long"}
	b := Finding{Rule: "lll", File: "b.go", Line: 1, Column: 1, Message: "long"}
	in := []Finding{b, a, b, a}
	want := []Finding{a, a, b, b}
	if got := sorted(in); !slices.Equal(got, want) {
		t.Errorf("sorted = %v, want %v", got, want)
	}
	if !slices.Equal(in, []Finding{b, a, b, a}) {
		t.Errorf("sorted changed its argument to %v", in)
	}
}
