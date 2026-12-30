package tracker

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseIssueKeyAndMatch(t *testing.T) {
	for _, raw := range []string{"SPA-10", "spa-10", "#42", "ABC-1", "123"} {
		k, err := ParseIssueKey(raw)
		if err != nil {
			t.Fatalf("ParseIssueKey(%q) error = %v", raw, err)
		}
		if k.Key() != strings.ToUpper(raw) {
			t.Errorf("Key(%q) = %q, want %q", raw, k.Key(), strings.ToUpper(raw))
		}
	}
	lower, err := ParseIssueKey("spa-10")
	if err != nil {
		t.Fatal(err)
	}
	upper, err := ParseIssueKey("SPA-10")
	if err != nil {
		t.Fatal(err)
	}
	other, err := ParseIssueKey("SPA-11")
	if err != nil {
		t.Fatal(err)
	}
	if !lower.Equal(upper) || lower.Equal(other) {
		t.Errorf("Equal mismatch: lower==upper=%v lower==other=%v",
			lower.Equal(upper), lower.Equal(other))
	}
	var zero IssueKey
	if zero.Key() != "" || !zero.Equal(IssueKey{}) {
		t.Errorf("zero IssueKey = %q", zero.Key())
	}
}

func TestParseIssueKeyRejectsInvalid(t *testing.T) {
	for _, raw := range []string{
		"", " ", "   ", "\t", "SPA 10", "SPA\t10", "SPA\n10", "SPA\r10",
		" SPA-10", "SPA-10 ",
	} {
		_, err := ParseIssueKey(raw)
		if !errors.Is(err, ErrIssueKey) {
			t.Errorf("ParseIssueKey(%q) = %v, want ErrIssueKey", raw, err)
		}
		if strings.TrimSpace(raw) != "" && strings.Contains(err.Error(), raw) {
			t.Errorf("ParseIssueKey(%q) echoed raw input: %q", raw, err.Error())
		}
	}
}

func TestIssueSince(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if got := (Issue{}).Since(); !got.IsZero() {
		t.Errorf("empty Since = %v, want zero", got)
	}
	issue := Issue{History: []StateChange{
		{StartedAt: t1}, {StartedAt: t2}, {StartedAt: t3},
	}}
	if got := issue.Since(); !got.Equal(t2) {
		t.Errorf("Since = %v, want %v", got, t2)
	}
}
