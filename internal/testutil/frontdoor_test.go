package testutil

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestBehindTheDoor checks that BehindTheDoor names each way in which the
// planted door in testdata/door lets a type from its internal out, and
// neither an error variable set from behind it nor an unexported field.
func TestBehindTheDoor(t *testing.T) {
	t.Chdir(filepath.Join("testdata", "door"))
	got, err := BehindTheDoor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const inside = " names example.com/door/internal/inside."
	want := []string{
		"Alias" + inside + "T",
		"Argument" + inside + "T",
		"Constrained" + inside + "Constraint",
		"Field.X" + inside + "T",
		"Hidden.Z" + inside + "T",
		"Instance" + inside + "T",
		"Method.Get" + inside + "T",
		"Posted" + inside + "T",
		"Promoted.embedded.Y" + inside + "T",
		"Result" + inside + "T",
		"Rooted names example.com/door/internal.Root",
		"Status" + inside + "Status",
		"Unused" + inside + "Constraint",
		"Variable" + inside + "T",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
