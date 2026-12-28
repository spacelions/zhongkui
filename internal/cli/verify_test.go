package cli

import (
	"strings"
	"testing"
)

func TestVerifyOnlyFlagListsSize(t *testing.T) {
	stdout, stderr, err := run(t, "verify", "--help")
	if err != nil || stderr != "" {
		t.Fatalf("verify --help = %q, %q, %v", stdout, stderr, err)
	}
	for _, want := range []string{
		"build, lint, test, security or size",
		"product code size check",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("verify --help missing %q:\n%s", want, stdout)
		}
	}

	_, _, err = run(t, "verify", "--only", "unknown")
	wantErr := "must be build, lint, test, security or size"
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Errorf("verify --only unknown = %v, want %q", err, wantErr)
	}
}
