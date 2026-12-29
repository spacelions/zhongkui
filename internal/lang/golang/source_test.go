package golang

import "testing"

func TestIsSource(t *testing.T) {
	for path, want := range map[string]bool{
		"a.go":                 true,
		"internal/x/a_test.go": true,
		"internal/_x/.a.go":    true,
		"README.md/x.go":       true,
		"a.GO":                 false,
		"a.Go":                 false,
		"a.txt":                false,
		"a.go.txt":             false,
		"ago":                  false,
		"x.go/a.md":            false,
		"go.mod":               false,
		"":                     false,
	} {
		if got := IsSource(path); got != want {
			t.Errorf("IsSource(%q) = %v, want %v", path, got, want)
		}
	}
}
