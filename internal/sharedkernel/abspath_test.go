package sharedkernel

import (
	"errors"
	"strings"
	"testing"
)

func TestParseAbsPathValid(t *testing.T) {
	clean := []string{"/a", "/usr/bin/tool", "/dir with 'q'/x"}
	for _, raw := range clean {
		got, err := ParseAbsPath(raw)
		if err != nil {
			t.Fatalf("ParseAbsPath(%q) unexpected error: %v", raw, err)
		}
		if got.String() != raw {
			t.Errorf("String() = %q, want %q", got.String(), raw)
		}
		if !got.IsClean() {
			t.Errorf("AbsPath(%q).IsClean() = false, want true", raw)
		}
	}

	unclean := []string{"/a/../b", "/a/./b", "/a//b", "/a/b/"}
	for _, raw := range unclean {
		got, err := ParseAbsPath(raw)
		if err != nil {
			t.Fatalf("ParseAbsPath(%q) unexpected error: %v", raw, err)
		}
		if got.String() != raw {
			t.Errorf("String() = %q, want %q", got.String(), raw)
		}
		if got.IsClean() {
			t.Errorf("AbsPath(%q).IsClean() = true, want false", raw)
		}
	}

	var zero AbsPath
	if zero.String() != "" || zero.IsClean() {
		t.Errorf("zero AbsPath = (%q, clean=%v)", zero.String(), zero.IsClean())
	}
}

func TestParseAbsPathRejected(t *testing.T) {
	invalid := []string{
		"",
		"/",
		"//",
		"///",
		"/.",
		"/./",
		"/..",
		"/../..",
		"/a/..",
		"/a/b/../..",
		"rel/path",
		"a",
		"/a\x00b",
		"/a\nb",
		"/a\rb",
	}
	for _, raw := range invalid {
		got, err := ParseAbsPath(raw)
		if !errors.Is(err, ErrAbsPath) {
			t.Errorf("ParseAbsPath(%q) err = %v, want ErrAbsPath", raw, err)
		}
		if got != (AbsPath{}) {
			t.Errorf("ParseAbsPath(%q) returned non-zero %+v", raw, got)
		}
		if strings.Contains(err.Error(), "/a\x00b") ||
			strings.Contains(err.Error(), "rel/path") {
			t.Errorf("ParseAbsPath leaked raw input in error: %v", err)
		}
	}
}
