package repository

import (
	"strings"
	"testing"
)

func TestValid(t *testing.T) {
	for _, good := range []string{"owner/name", "owner/.config"} {
		if !Valid(good) {
			t.Errorf("Valid(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{
		"", "owner", "owner/name/more", "owner/...", "owner/na me", "owner/name\n",
	} {
		if Valid(bad) {
			t.Errorf("Valid(%q) = true, want false", bad)
		}
	}
}

func TestOf(t *testing.T) {
	for _, address := range []string{
		"https://github.com/owner/na.me",
		"https://github.com/owner/na.me.git",
		"https://github.com/owner/na.me/",
		"HTTPS://GitHub.com/owner/na.me.GIT",
		"http://github.com/owner/na.me",
		"https://user:secret@github.com/owner/na.me.git",
		"ssh://git@github.com/owner/na.me.git",
		"ssh://git@github.com:22/owner/na.me.git",
		"git://github.com/owner/na.me.git",
		"git@github.com:owner/na.me.git",
		"github.com:owner/na.me",
		"git@github.com:/owner/na.me",
	} {
		got, err := Of(address)
		if err != nil || got != "owner/na.me" {
			t.Errorf("Of(%q) = %q, %v", address, got, err)
		}
	}
	for _, address := range []string{
		"", "/a/folder", "owner/name", "https://gitlab.com/owner/name",
		"https://user:secret@example.com/owner/name",
		"https://github.com.example.com/owner/name",
		"https://example.com/github.com/owner/name",
		"git@example.com:owner/name", "https://github.com/owner",
		"https://github.com/owner/name/more", "https://github.com/../name",
		"https://github.com/owner/na me", "https://github.com/owner/name?a",
	} {
		got, err := Of(address)
		if err == nil || got != "" || strings.Contains(err.Error(), "secret") {
			t.Errorf("Of(%q) = %q, %v", address, got, err)
		}
	}
}
