package sharedkernel

import (
	"errors"
	"strings"
	"testing"
)

func TestParseCommitSHAValid(t *testing.T) {
	sha1 := "0123456789abcdef0123456789abcdef01234567"
	sha256 := sha1 + "89abcdef0123456789abcdef"
	for _, raw := range []string{sha1, sha256} {
		got, err := ParseCommitSHA(raw)
		if err != nil {
			t.Fatalf("ParseCommitSHA(%q) unexpected error: %v", raw, err)
		}
		if got.String() != raw {
			t.Errorf("String() = %q, want %q", got.String(), raw)
		}
	}
	if (CommitSHA{}).String() != "" {
		t.Errorf("zero CommitSHA.String() = %q, want empty", (CommitSHA{}).String())
	}
}

func TestParseCommitSHARejected(t *testing.T) {
	base := strings.Repeat("a", 40)
	invalid := []string{
		"",
		strings.Repeat("a", 39),
		strings.Repeat("a", 41),
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		"A" + base[1:],
		base[:39] + "F",
		base[:39] + "g",
		base[:39] + "/",
		base[:39] + ":",
		base[:39] + "`",
		base[:39] + " ",
		base[:39] + "\n",
		base[:39] + "\x00",
		strings.Repeat("a", 39) + "中",
	}
	for _, raw := range invalid {
		got, err := ParseCommitSHA(raw)
		if !errors.Is(err, ErrCommitSHA) {
			t.Errorf("ParseCommitSHA(%q) err = %v, want ErrCommitSHA", raw, err)
		}
		if got != (CommitSHA{}) {
			t.Errorf("ParseCommitSHA(%q) returned non-zero %+v", raw, got)
		}
		if raw != "" && strings.Contains(err.Error(), raw) {
			t.Errorf("ParseCommitSHA leaked raw input in error: %v", err)
		}
	}
}
