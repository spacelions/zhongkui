package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
)

func TestReadLocalConfig(t *testing.T) {
	// Non-absolute home fails cleanly.
	if _, err := ReadLocalConfig("relative"); err == nil {
		t.Error("relative home succeeded")
	}

	// Missing directory returns defaults.
	home := t.TempDir()
	got, err := ReadLocalConfig(home)
	if err != nil ||
		got.Reviews.MaxConcurrent != config.DefaultMaxConcurrentReviews {
		t.Fatalf("missing dir = %+v, %v", got, err)
	}

	// Existing directory without config.toml returns defaults.
	cfgPath := LocalConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err = ReadLocalConfig(home)
	if err != nil ||
		got.Reviews.MaxConcurrent != config.DefaultMaxConcurrentReviews {
		t.Fatalf("missing file = %+v, %v", got, err)
	}

	// Valid file overrides max_concurrent.
	if err := os.WriteFile(
		cfgPath, []byte("[reviews]\nmax_concurrent = 3\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	got, err = ReadLocalConfig(home)
	if err != nil || got.Reviews.MaxConcurrent != 3 {
		t.Fatalf("valid file = %+v, %v", got, err)
	}

	// Invalid values and unknown keys return parse errors.
	for _, bad := range []string{
		"[reviews]\nmax_concurrent = 0\n",
		"[reviews]\nunknown = 1\n",
		"[reviews\n",
	} {
		if err := os.WriteFile(cfgPath, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadLocalConfig(home); err == nil {
			t.Errorf("ReadLocalConfig(%q) succeeded", bad)
		}
	}

	// Oversized file (> 64 KiB) is rejected instead of silently truncated.
	oversized := "[reviews]\nmax_concurrent = 2\n" +
		strings.Repeat("#", maxLocalConfigBytes)
	if err := os.WriteFile(cfgPath, []byte(oversized), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLocalConfig(home); err == nil ||
		!strings.Contains(err.Error(), "exceeds 64 KiB") {
		t.Errorf("oversized config.toml = %v", err)
	}

	// Symlink at config.toml is refused (not a regular file).
	target := filepath.Join(t.TempDir(), "other.toml")
	if err := os.WriteFile(target, []byte("[reviews]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, cfgPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLocalConfig(home); err == nil ||
		!strings.Contains(err.Error(), "regular file") {
		t.Errorf("symlink config.toml = %v", err)
	}
}
