package tracker

import (
	"errors"
	"strings"
	"testing"
)

func TestIssueKey(t *testing.T) {
	for _, bad := range []string{"", " ", "SPA 1", "SPA\t1", "SPA\n1", "SPA\r1"} {
		if _, err := ParseIssueKey(bad); !errors.Is(err, ErrIssueKey) ||
			(strings.TrimSpace(bad) != "" && strings.Contains(err.Error(), bad)) {
			t.Errorf("ParseIssueKey(%q) err = %v; want ErrIssueKey without echoing input", bad, err)
		}
	}
	a, err := ParseIssueKey("spa-42")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseIssueKey("SPA-42")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseIssueKey("SPA-43")
	if err != nil {
		t.Fatal(err)
	}
	if a.Key() != "SPA-42" || !a.Equal(b) || a.Equal(c) {
		t.Errorf("a=%v b=%v c=%v", a, b, c)
	}
}
