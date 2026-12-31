package keychain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/auth"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestMain puts the fake security first on PATH before any test runs, so none
// can reach the machine's own keychain.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}

// workDir gives the fake security a directory of the test's own.
func workDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("WORK", dir)
	return dir
}

// calls returns what the fake security noted, or "" when it never ran.
func calls(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "security.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

// TestSetGetDelete checks that a key is kept, replaced, read and removed in
// the entry zk:<service> with the account zk, that a missing entry gives
// auth.ErrNotKept, and that no key is on the command line of security.
func TestSetGetDelete(t *testing.T) {
	dir := workDir(t)
	var k Store
	ctx := t.Context()
	for _, key := range []string{"first-key", "lin_api_second"} {
		if err := k.Set(ctx, "linear", key); err != nil {
			t.Fatalf("Set: %v", err)
		}
		got, err := k.Get(ctx, "linear")
		if err != nil || got != key {
			t.Fatalf("Get = %q, %v; want %q", got, err, key)
		}
	}
	if err := k.Delete(ctx, "linear"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := k.Get(ctx, "linear"); !errors.Is(err, auth.ErrNotKept) {
		t.Errorf("Get after Delete: %v, want auth.ErrNotKept", err)
	}
	if err := k.Delete(ctx, "linear"); !errors.Is(err, auth.ErrNotKept) {
		t.Errorf("a second Delete: %v, want auth.ErrNotKept", err)
	}
	if strings.Contains(calls(t, dir), "lin_api_second") {
		t.Error("a key was on the command line of security")
	}
	set := "-i\nadd-generic-password -U -a zk -s zk:linear -w <key>\n"
	get := "find-generic-password -a zk -s zk:linear -w\n"
	del := "delete-generic-password -a zk -s zk:linear\n"
	want := set + get + set + get + del + get + del
	if got := calls(t, dir); got != want {
		t.Errorf("security ran:\n%s\nwant:\n%s", got, want)
	}
}

// TestSetRefuses checks every service and key that security -i would split,
// cut or stop on, and that security does not run for them.
func TestSetRefuses(t *testing.T) {
	long := strings.Repeat("k", maxWord+1)
	words := []string{
		"", "a b", "a\tb", "a\nb", "a\rb", "a\x00b", "a\x7fb", "kéy",
		`a"b`, "a'b", `a\b`, "-key", long,
	}
	dir := workDir(t)
	for _, word := range words {
		err := Store{}.Set(t.Context(), "linear", word)
		if !errors.Is(err, errKey) {
			t.Errorf("Set with the key %q: %v, want errKey", word, err)
		}
		err = Store{}.Set(t.Context(), word, "key")
		if !errors.Is(err, errService) {
			t.Errorf("Set with the service %q: %v, want errService", word, err)
		}
	}
	if got := calls(t, dir); got != "" {
		t.Errorf("security ran:\n%s", got)
	}
}

// TestSetTakes checks the longest key and the characters at both ends of
// what is taken.
func TestSetTakes(t *testing.T) {
	workDir(t)
	for _, key := range []string{strings.Repeat("k", maxWord), "!~-$*?[;#"} {
		if err := (Store{}).Set(t.Context(), "linear", key); err != nil {
			t.Fatalf("Set: %v", err)
		}
		got, err := Store{}.Get(t.Context(), "linear")
		if err != nil || got != key {
			t.Errorf("Get = %q, %v; want %q", got, err, key)
		}
	}
}

func TestEmptyService(t *testing.T) {
	dir := workDir(t)
	if _, err := (Store{}).Get(t.Context(), ""); !errors.Is(err, errService) {
		t.Errorf("Get: %v, want errService", err)
	}
	err := Store{}.Delete(t.Context(), "")
	if !errors.Is(err, errService) {
		t.Errorf("Delete: %v, want errService", err)
	}
	if got := calls(t, dir); got != "" {
		t.Errorf("security ran:\n%s", got)
	}
}

// TestFailure checks that a failure gives the exit status and nothing that
// security printed, and that only Get and Delete take 44 for a missing entry.
func TestFailure(t *testing.T) {
	workDir(t)
	var k Store
	ctx := t.Context()
	for code, want := range map[string]string{
		"1":  "security failed: exit status 1",
		"44": "security failed: exit status 44",
	} {
		t.Setenv("FAKE_SECURITY_FAIL", code)
		err := k.Set(ctx, "linear", "key")
		if err == nil || err.Error() != want {
			t.Errorf("Set: %v, want %q", err, want)
		}
	}
	t.Setenv("FAKE_SECURITY_FAIL", "1")
	want := "security failed: exit status 1"
	if _, err := k.Get(ctx, "linear"); err == nil || err.Error() != want {
		t.Errorf("Get: %v, want %q", err, want)
	}
	if err := k.Delete(ctx, "linear"); err == nil || err.Error() != want {
		t.Errorf("Delete: %v, want %q", err, want)
	}
}

func TestSecurityMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Store{}.Get(t.Context(), "linear")
	if err == nil || !strings.HasPrefix(err.Error(), "security failed: ") {
		t.Errorf("Get without security: %v", err)
	}
}

func TestPrintsNoKey(t *testing.T) {
	testutil.FakeProgram(t, "security", "#!/bin/sh\necho\n")
	_, err := Store{}.Get(t.Context(), "linear")
	if err == nil || err.Error() != "security printed no key" {
		t.Errorf("Get: %v", err)
	}
}

func TestInterrupted(t *testing.T) {
	workDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := Store{}.Set(ctx, "linear", "key")
	if !errors.Is(err, context.Canceled) ||
		err.Error() != "security was interrupted: context canceled" {
		t.Errorf("Set: %v", err)
	}
}
