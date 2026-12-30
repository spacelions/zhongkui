package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// fakeRemote builds a bare git repository at root/owner/name.git plus a fake
// git wrapper on PATH that redirects https://github.com/owner/name.git to it
// and logs every command and its environment to logFile.
type fakeRemote struct {
	remoteDir string
	logFile   string
	realGit   string
	binDir    string
}

func setupRemote(t *testing.T, owner, name string) (*fakeRemote, string) {
	t.Helper()
	testutil.ClearRepoEnv(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	initWork(t, work)
	remoteRoot := filepath.Join(base, "remotes")
	remoteDir := filepath.Join(remoteRoot, owner, name+".git")
	if err := os.MkdirAll(filepath.Dir(remoteDir), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, base, "clone", "-q", "--bare", work, remoteDir)

	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(base, "git.log")
	wrapper := `#!/bin/sh
printf 'ARGS:' >> "` + logFile + `"
for a in "$@"; do printf ' [%s]' "$a" >> "` + logFile + `"; done
printf '\nENV:' >> "` + logFile + `"
env | sort | tr '\n' ' ' >> "` + logFile + `"
printf '\n' >> "` + logFile + `"
if [ -n "$FAIL_ON_SUBCMD" ]; then
	case " $* " in
	*" $FAIL_ON_SUBCMD "*) echo "forced failure" >&2; exit 2 ;;
	esac
fi
first=1
for arg in "$@"; do
	if [ "$first" = 1 ]; then
		set --
		first=0
	fi
	case "$arg" in
	https://github.com/*)
		arg="` + remoteRoot + `/${arg#https://github.com/}"
		;;
	esac
	set -- "$@" "$arg"
done
exec "` + realGit + `" "$@"
`
	if err := os.WriteFile(
		filepath.Join(binDir, "git"), []byte(wrapper), 0o755,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &fakeRemote{
		remoteDir: remoteDir, logFile: logFile,
		realGit: realGit, binDir: binDir,
	}, work
}

func initWork(t *testing.T, work string) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME":         "zk test",
		"GIT_AUTHOR_EMAIL":        "zk@example.invalid",
		"GIT_COMMITTER_NAME":      "zk test",
		"GIT_COMMITTER_EMAIL":     "zk@example.invalid",
		"GIT_CONFIG_GLOBAL":       os.DevNull,
		"GIT_CONFIG_NOSYSTEM":     "1",
		"GIT_CEILING_DIRECTORIES": filepath.Dir(work),
	} {
		t.Setenv(k, v)
	}
	runGit(t, work, "init", "-q", "-b", "main")
	writeFile(t, work, ".gitattributes",
		"*.bin binary\n*.nodiff -diff\n*.go diff=evil\n")
	writeFile(t, work, "keep.txt", "keep\n")
	writeFile(t, work, "old.go", "package p\nvar x = 1\n")
	writeFile(t, work, "drop.txt", "gone\n")
	runGit(t, work, "add", ".")
	runGit(t, work, "commit", "-q", "-m", "initial")
}

func TestOpenCopyValidation(t *testing.T) {
	testutil.ClearRepoEnv(t)
	if _, err := OpenCopy(t.Context(), "relative/path", "o/r"); err == nil {
		t.Error("relative root succeeded")
	}
	root := t.TempDir()
	for _, bad := range []string{
		"", "owner", "owner/", "/repo", "a/b/c", "../repo", "owner/..",
		"owner/.", "owner/...", "-owner/repo", "owner/-repo", "owner/repo?x",
	} {
		if _, err := OpenCopy(t.Context(), root, bad); err == nil {
			t.Errorf("OpenCopy(%q) succeeded", bad)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Errorf("root touched on bad inputs: %v, %v", entries, err)
	}

	// OpenCopy strips inherited GIT_* variables before running git init.
	t.Setenv("GIT_DIR", "/nonexistent-git-dir")
	t.Setenv("GIT_WORK_TREE", "/nonexistent-work-tree")
	t.Setenv("GIT_INDEX_FILE", "/nonexistent-index")
	t.Setenv("GIT_OBJECT_DIRECTORY", "/nonexistent-objects")

	// Valid names with dots, underscores and capitals map to lowercase path.
	cp, err := OpenCopy(t.Context(), root, "Owner/My.Repo_1")
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(root, "owner", "my.repo_1.git")
	if cp.Repo().Dir != wantDir {
		t.Fatalf("dir = %q, want %q", cp.Repo().Dir, wantDir)
	}
	// Re-opening existing copy succeeds without re-initializing.
	again, err := OpenCopy(t.Context(), root, "Owner/My.Repo_1")
	if err != nil || again.Repo().Dir != wantDir {
		t.Fatalf("re-open = %+v, %v", again, err)
	}

	// Read-only parent fails MkdirAll.
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenCopy(t.Context(), locked, "o/r"); err == nil {
		t.Error("OpenCopy in read-only dir succeeded")
	}

	// Unreadable bare dir fails os.Stat(HEAD) with a non-NotExist error.
	unreadable := t.TempDir()
	bareDir := filepath.Join(unreadable, "o", "r.git")
	if err := os.MkdirAll(bareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bareDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bareDir, 0o700) })
	if _, err := OpenCopy(t.Context(), unreadable, "o/r"); err == nil {
		t.Error("OpenCopy with unreadable bare dir succeeded")
	}

	// Missing git on PATH fails git init --bare.
	t.Setenv("PATH", t.TempDir())
	if _, err := OpenCopy(t.Context(), t.TempDir(), "o/r"); err == nil {
		t.Error("OpenCopy without git succeeded")
	}
}

func TestCopyFetchAndCompare(t *testing.T) {
	testutil.ClearRepoEnv(t)
	remote, work := setupRemote(t, "owner", "repo")
	mergeBase := revParse(t, work, "main")

	// Create pull request branch with binary attribute, -diff attribute, NUL
	// bytes, rename, deletion, symlink, unusual filename, and lines starting
	// with diff markers (+++, @@, diff --git).
	runGit(t, work, "checkout", "-q", "-b", "feature1")
	writeFile(t, work, "secret.bin", "a\x00os/exec\n")
	writeFile(t, work, "hidden.nodiff", "net/http\n")
	writeFile(t, work, "my file 中文.go",
		"package p\n+++ fake header\n@@ -0,0 +1 @@\ndiff --git a/x b/x\n"+
			"no-newline")
	runGit(t, work, "mv", "old.go", "new.go")
	runGit(t, work, "rm", "-q", "drop.txt")
	if err := os.Symlink("keep.txt", filepath.Join(work, "link")); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", ".")
	runGit(t, work, "commit", "-q", "-m", "pull request changes")
	headSHA := revParse(t, work, "HEAD")

	// Advance main after the fork so mergeBase != mainPin.
	runGit(t, work, "checkout", "-q", "main")
	writeFile(t, work, "main-only.txt", "main moved\n")
	runGit(t, work, "add", "main-only.txt")
	runGit(t, work, "commit", "-q", "-m", "main commit")
	mainPin := revParse(t, work, "main")

	// Push both main and feature1 to the bare remote fixture.
	runGit(t, work, "push", "-q", remote.remoteDir, "main", "feature1")

	cp, err := OpenCopy(t.Context(), t.TempDir(), "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	// Poison bare repo config with a broken external diff driver to verify
	// isolatedConfig + --no-ext-diff + --no-textconv ignore it.
	runGit(t, cp.Repo().Dir, "config", "diff.evil.textconv", "exit 1")
	runGit(t, cp.Repo().Dir, "config", "diff.evil.command", "exit 1")

	// Truncate the wrapper log so it records only the isolated Copy calls.
	if err := os.WriteFile(remote.logFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Pollute environment with secrets & user git vars to prove isolation.
	t.Setenv("GITHUB_TOKEN", "ghp_secret_must_not_leak")
	t.Setenv("GH_TOKEN", "gho_secret_must_not_leak")
	t.Setenv("GIT_CONFIG_GLOBAL", "/tmp/nonexistent-user-config")
	t.Setenv("GIT_DIR", filepath.Join(work, ".git"))
	t.Setenv("GIT_WORK_TREE", work)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(work, ".git", "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(work, ".git", "objects"))
	t.Setenv("HOME", "/tmp/fake-user-home")

	branch, err := cp.Fetch(t.Context(), mainPin, headSHA)
	if err != nil || branch != (Branch{Name: "origin/main", SHA: mainPin}) {
		t.Fatalf("Fetch = %+v, %v", branch, err)
	}
	// Verify BaseFile works on the isolated copy.
	data, err := cp.Repo().BaseFile(t.Context(), branch, "main-only.txt")
	if err != nil || string(data) != "main moved\n" {
		t.Fatalf("BaseFile = %q, %v", data, err)
	}

	got, err := cp.Compare(t.Context(), mainPin, headSHA)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if got.Main != branch || got.MergeBase != mergeBase {
		t.Errorf("Main/MergeBase = %+v, %q; want %+v, %q",
			got.Main, got.MergeBase, branch, mergeBase)
	}
	wantFiles := []string{
		"drop.txt", "hidden.nodiff", "link", "my file 中文.go",
		"new.go", "old.go", "secret.bin",
	}
	if !slices.Equal(got.ChangedFiles, wantFiles) {
		t.Errorf("ChangedFiles = %q, want %q", got.ChangedFiles, wantFiles)
	}
	for _, wantLine := range []string{
		"a\x00os/exec", "net/http", "package p", "+++ fake header",
		"@@ -0,0 +1 @@", "diff --git a/x b/x", "no-newline",
		"var x = 1", "keep.txt",
	} {
		if !slices.Contains(got.AddedLines, wantLine) {
			t.Errorf("AddedLines missing %q: %q", wantLine, got.AddedLines)
		}
	}
	for _, forbidden := range []string{"gone", "b/new.go", "main moved"} {
		if slices.Contains(got.AddedLines, forbidden) {
			t.Errorf("AddedLines unexpectedly contains %q", forbidden)
		}
	}

	// Verify isolated environment & flags in git.log.
	logged, err := os.ReadFile(remote.logFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(logged)
	for _, secret := range []string{
		"ghp_secret_must_not_leak", "gho_secret_must_not_leak",
		"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=",
		"GIT_OBJECT_DIRECTORY=", "HOME=/tmp/fake-user-home",
	} {
		if strings.Contains(text, secret) {
			t.Errorf("isolated git leaked %q:\n%s", secret, text)
		}
	}
	for _, flag := range []string{
		"[credential.helper=]", "[core.hooksPath=" + os.DevNull + "]",
		"[submodule.recurse=false]", "[--no-tags]", "[--no-recurse-submodules]",
		"[--end-of-options]", "[https://github.com/owner/repo.git]",
		"HOME=" + cp.Repo().Dir,
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1",
	} {
		if !strings.Contains(text, flag) {
			t.Errorf("isolated git missing %q:\n%s", flag, text)
		}
	}
}

func TestCopyErrors(t *testing.T) {
	testutil.ClearRepoEnv(t)
	remote, work := setupRemote(t, "owner", "repo")
	mainSHA := revParse(t, work, "main")
	treeSHA := revParse(t, work, "main^{tree}")

	// Zero Copy is rejected.
	if _, err := (Copy{}).Fetch(t.Context(), mainSHA, mainSHA); err == nil {
		t.Error("zero Copy.Fetch succeeded")
	}
	if _, err := (Copy{}).Compare(t.Context(), mainSHA, mainSHA); err == nil {
		t.Error("zero Copy.Compare succeeded")
	}

	cp, err := OpenCopy(t.Context(), t.TempDir(), "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	// Invalid OIDs rejected before invoking git.
	for _, bad := range []string{
		"", "main", mainSHA[:7], strings.ToUpper(mainSHA), "--opt",
	} {
		if _, err := cp.Fetch(t.Context(), bad, mainSHA); err == nil {
			t.Errorf("Fetch bad mainPin %q succeeded", bad)
		}
		if _, err := cp.Fetch(t.Context(), mainSHA, bad); err == nil {
			t.Errorf("Fetch bad head %q succeeded", bad)
		}
	}

	// Compare before Fetch fails because origin/main is missing.
	if _, err := cp.Compare(t.Context(), mainSHA, mainSHA); err == nil ||
		!strings.Contains(err.Error(), "base branch origin/main not found") {
		t.Errorf("Compare before fetch = %v", err)
	}

	// Fetch with wrong pin returns ErrPinMismatch.
	wrongPin := strings.Repeat("0", 40)
	if _, err := cp.Fetch(t.Context(), wrongPin, mainSHA); !errors.Is(
		err, ErrPinMismatch,
	) {
		t.Errorf("Fetch pin mismatch = %v, want ErrPinMismatch", err)
	}
	if _, err := cp.Compare(t.Context(), wrongPin, mainSHA); !errors.Is(
		err, ErrPinMismatch,
	) {
		t.Errorf("Compare pin mismatch = %v, want ErrPinMismatch", err)
	}

	// Fetch with unreachable object fails git fetch.
	if _, err := cp.Fetch(t.Context(), mainSHA, wrongPin); err == nil ||
		!strings.HasPrefix(err.Error(), "git fetch:") {
		t.Errorf("Fetch unreachable head = %v", err)
	}

	// Fetch with a tree OID (non-commit) when remote allows any object fails
	// the post-fetch commit verification.
	runGit(t, remote.remoteDir, "config", "uploadpack.allowAnySHA1InWant",
		"true")
	if _, err := cp.Fetch(t.Context(), mainSHA, treeSHA); err == nil ||
		!strings.Contains(err.Error(), "not found") {
		t.Errorf("Fetch tree OID = %v", err)
	}

	// Orphan commit has no merge base with main.
	runGit(t, work, "checkout", "-q", "--orphan", "lonely")
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "lonely")
	lonelySHA := revParse(t, work, "HEAD")
	runGit(t, work, "push", "-q", remote.remoteDir, "lonely")
	if _, err := cp.Fetch(t.Context(), mainSHA, lonelySHA); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.Compare(t.Context(), mainSHA, lonelySHA); err == nil ||
		!strings.HasPrefix(err.Error(), "git merge-base:") {
		t.Errorf("Compare orphan = %v", err)
	}

	// Cover post-fetch Commit error and Compare diff-tree errors by injecting
	// targeted command failures in a copy's PATH wrapper.
	runGit(t, work, "checkout", "-q", "main")
	if _, err := cp.Fetch(t.Context(), mainSHA, mainSHA); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []struct {
		flag string
		call func() error
	}{
		{
			"--name-only",
			func() error {
				_, err := cp.Compare(t.Context(), mainSHA, mainSHA)
				return err
			},
		},
		{
			"--unified=0",
			func() error {
				_, err := cp.Compare(t.Context(), mainSHA, mainSHA)
				return err
			},
		},
		{
			"rev-parse",
			func() error {
				_, err := cp.Fetch(t.Context(), mainSHA, mainSHA)
				return err
			},
		},
	} {
		// Re-write a tiny wrapper that fails only on the specific flag without
		// relying on env inheritance (since isolatedEnv strips FAIL_ON_SUBCMD).
		bin := t.TempDir()
		script := `#!/bin/sh
case " $* " in
*" ` + sub.flag + ` "*) echo "injected fail" >&2; exit 2 ;;
esac
first=1
for arg in "$@"; do
	if [ "$first" = 1 ]; then set --; first=0; fi
	case "$arg" in
	https://github.com/*) arg="` + filepath.Dir(filepath.Dir(remote.remoteDir)) +
			`/${arg#https://github.com/}" ;;
	esac
	set -- "$@" "$arg"
done
exec "` + remote.realGit + `" "$@"
`
		if err := os.WriteFile(
			filepath.Join(bin, "git"), []byte(script), 0o755,
		); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		if err := sub.call(); err == nil {
			t.Errorf("expected error when %q fails", sub.flag)
		}
	}

	// Also cover Fetch failing on rev-parse^{commit} for headSHA specifically
	// (after BaseBranch succeeds).
	bin := t.TempDir()
	script := `#!/bin/sh
case " $* " in
*" ` + mainSHA + `^{commit} "*) echo "head rev-parse fail" >&2; exit 2 ;;
esac
first=1
for arg in "$@"; do
	if [ "$first" = 1 ]; then set --; first=0; fi
	case "$arg" in
	https://github.com/*) arg="` + filepath.Dir(filepath.Dir(remote.remoteDir)) +
		`/${arg#https://github.com/}" ;;
	esac
	set -- "$@" "$arg"
done
exec "` + remote.realGit + `" "$@"
`
	if err := os.WriteFile(
		filepath.Join(bin, "git"), []byte(script), 0o755,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := cp.Fetch(t.Context(), mainSHA, mainSHA); err == nil {
		t.Error("expected error when head Commit check fails")
	}
}

func TestCopyFetchCancelKillsGroup(t *testing.T) {
	testutil.ClearRepoEnv(t)
	cp, err := OpenCopy(t.Context(), t.TempDir(), "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	bin := t.TempDir()
	// Spawn a background grandchild holding stdout/stderr open so Fetch would
	// hang if cancellation only killed the immediate git process.
	script := `#!/bin/sh
sleep 30 &
child=$!
printf '%s\n' "$child" > "` + pidFile + `.tmp"
mv "` + pidFile + `.tmp" "` + pidFile + `"
wait "$child"
`
	if err := os.WriteFile(
		filepath.Join(bin, "git"), []byte(script), 0o755,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	sha := strings.Repeat("a", 40)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, fetchErr := cp.Fetch(ctx, sha, sha)
		done <- fetchErr
	}()

	childPID := waitForPID(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(childPID, syscall.SIGKILL) })
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Fetch succeeded after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Fetch hung after cancellation")
	}

	waitForGone(t, childPID)
}

func waitForPID(t *testing.T, path string) int {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(5 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			pid, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
			if convErr != nil {
				t.Fatal(convErr)
			}
			return pid
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", path)
		}
	}
}

func waitForGone(t *testing.T, pid int) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(2 * time.Second)
	for {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("grandchild process %d survived cancellation", pid)
		}
	}
}

func TestCopyWorktreeBlobIDAndDiffPatch(t *testing.T) {
	testutil.ClearRepoEnv(t)
	remote, work := setupRemote(t, "owner", "repo")

	// Create a pull request branch containing a symlink pointing outside the
	// repository plus a normal file change.
	runGit(t, work, "checkout", "-q", "-b", "feature-wt")
	writeFile(t, work, "added.go", "package p\nconst v = 42\n")
	if err := os.Symlink("/etc/hosts", filepath.Join(work, "escape")); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", ".")
	runGit(t, work, "commit", "-q", "-m", "pull request worktree")
	headSHA := revParse(t, work, "HEAD")

	runGit(t, work, "checkout", "-q", "main")
	mainSHA := revParse(t, work, "main")
	runGit(t, work, "push", "-q", remote.remoteDir, "main", "feature-wt")

	cp, err := OpenCopy(t.Context(), t.TempDir(), "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	// Plant a post-checkout hook in the bare repo to prove hooks are disabled.
	hookMarker := filepath.Join(t.TempDir(), "hook-ran")
	hookPath := filepath.Join(cp.Repo().Dir, "hooks", "post-checkout")
	if err := os.MkdirAll(filepath.Dir(hookPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		hookPath, []byte("#!/bin/sh\necho ran > '"+hookMarker+"'\n"), 0o755,
	); err != nil {
		t.Fatal(err)
	}

	branch, err := cp.Fetch(t.Context(), mainSHA, headSHA)
	if err != nil {
		t.Fatal(err)
	}

	// Verify BlobID returns exact blob OID on main and false for missing file.
	wantBlob := revParse(t, work, mainSHA+":keep.txt")
	gotBlob, found, err := cp.Repo().BlobID(t.Context(), branch, "keep.txt")
	if err != nil || !found || gotBlob != wantBlob {
		t.Fatalf("BlobID(keep.txt) = (%q, %v, %v), want %q",
			gotBlob, found, err, wantBlob)
	}
	if _, found, err := cp.Repo().BlobID(
		t.Context(), branch, "nope",
	); err != nil || found {
		t.Fatalf("BlobID(nope) = (%v, %v)", found, err)
	}
	// Tree object (directory) is not a blob -> found=false.
	if _, found, err := cp.Repo().BlobID(
		t.Context(), Branch{Name: "feature-wt", SHA: headSHA}, "",
	); err != nil || found {
		t.Fatalf("BlobID(root tree) = (%v, %v)", found, err)
	}

	// Verify DiffPatch returns full unified diff without external drivers.
	patch, err := cp.DiffPatch(t.Context(), mainSHA, headSHA)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(patch), "const v = 42") ||
		!strings.Contains(string(patch), "diff --git a/added.go b/added.go") {
		t.Fatalf("unexpected DiffPatch:\n%s", patch)
	}

	// AddWorktree checks out headSHA detached, disables hooks, and materializes
	// symlinks safely as regular files (not OS symlinks).
	wtDir := filepath.Join(t.TempDir(), "checkout")
	if err := cp.AddWorktree(t.Context(), wtDir, headSHA); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hookMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("git post-checkout hook executed: %v", err)
	}
	info, err := os.Lstat(wtDir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("worktree dir mode = %v, %v", info, err)
	}
	if got := revParse(t, wtDir, "HEAD"); got != headSHA {
		t.Errorf("worktree HEAD = %q, want %q", got, headSHA)
	}
	linkInfo, err := os.Lstat(filepath.Join(wtDir, "escape"))
	if err != nil || !linkInfo.Mode().IsRegular() {
		t.Fatalf("escape link not materialized as regular file: %v %v",
			linkInfo, err)
	}
	linkData, err := os.ReadFile(filepath.Join(wtDir, "escape"))
	if err != nil || string(linkData) != "/etc/hosts" {
		t.Errorf("escape content = %q, %v", linkData, err)
	}
	// Adding a second worktree at an already-existing dir fails.
	if err := cp.AddWorktree(t.Context(), wtDir, headSHA); err == nil {
		t.Error("AddWorktree on existing dir succeeded")
	}

	// RemoveWorktree removes dir and prunes admin entries cleanly.
	if err := cp.RemoveWorktree(t.Context(), wtDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(wtDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree still exists: %v", err)
	}
	// Idempotent when already absent.
	if err := cp.RemoveWorktree(t.Context(), wtDir); err != nil {
		t.Errorf("second RemoveWorktree: %v", err)
	}

	// Locked worktree (e.g., interrupted setup) is still removed and leaves no
	// stale administrative entry in the bare copy.
	lockedDir := filepath.Join(t.TempDir(), "locked-checkout")
	if err := cp.AddWorktree(t.Context(), lockedDir, headSHA); err != nil {
		t.Fatal(err)
	}
	adminRoot := filepath.Join(cp.Repo().Dir, "worktrees")
	adminEntries, err := os.ReadDir(adminRoot)
	if err != nil || len(adminEntries) != 1 {
		t.Fatalf("worktrees admin entries = %v, %v", adminEntries, err)
	}
	lockFile := filepath.Join(adminRoot, adminEntries[0].Name(), "locked")
	if err := os.WriteFile(lockFile, []byte("interrupted\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cp.RemoveWorktree(t.Context(), lockedDir); err != nil {
		t.Fatalf("RemoveWorktree locked worktree: %v", err)
	}
	if _, err := os.Lstat(lockedDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("locked worktree still exists: %v", err)
	}
	if left, err := os.ReadDir(adminRoot); err == nil && len(left) != 0 {
		t.Errorf("stale worktree admin entries remained: %v", left)
	}

	// Unregistered directory with read-only nested dir falls back to safe
	// unlock+remove without failing.
	stray := filepath.Join(t.TempDir(), "stray")
	nested := filepath.Join(stray, "sub")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(nested, "f.txt"), []byte("ro"), 0o400,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(nested, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := cp.RemoveWorktree(t.Context(), stray); err != nil {
		t.Fatalf("RemoveWorktree stray read-only dir: %v", err)
	}
	if _, err := os.Lstat(stray); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stray dir still exists: %v", err)
	}
}

func TestCopyWorktreeAndDiffPatchErrors(t *testing.T) {
	testutil.ClearRepoEnv(t)
	remote, work := setupRemote(t, "owner", "repo")
	mainSHA := revParse(t, work, "main")
	runGit(t, work, "checkout", "-q", "--orphan", "orphan-wt")
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "orphan")
	orphanSHA := revParse(t, work, "HEAD")
	runGit(t, work, "checkout", "-q", "main")
	runGit(t, work, "push", "-q", remote.remoteDir, "main", "orphan-wt")

	// Zero Copy rejected.
	if _, err := (Copy{}).DiffPatch(t.Context(), mainSHA, mainSHA); err == nil {
		t.Error("zero Copy.DiffPatch succeeded")
	}
	if err := (Copy{}).AddWorktree(
		t.Context(), filepath.Join(t.TempDir(), "wt"), mainSHA,
	); err == nil {
		t.Error("zero Copy.AddWorktree succeeded")
	}
	if err := (Copy{}).RemoveWorktree(
		t.Context(), filepath.Join(t.TempDir(), "wt"),
	); err == nil {
		t.Error("zero Copy.RemoveWorktree succeeded")
	}

	cp, err := OpenCopy(t.Context(), t.TempDir(), "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	// DiffPatch before fetch fails pinnedMain.
	if _, err := cp.DiffPatch(t.Context(), mainSHA, mainSHA); err == nil {
		t.Error("DiffPatch before fetch succeeded")
	}
	if _, err := cp.Fetch(t.Context(), mainSHA, orphanSHA); err != nil {
		t.Fatal(err)
	}
	// DiffPatch with orphan fails mergeBase.
	if _, err := cp.DiffPatch(t.Context(), mainSHA, orphanSHA); err == nil {
		t.Error("DiffPatch orphan succeeded")
	}

	// Bad paths and SHAs.
	for _, badDir := range []string{"", "rel", "/", "//", "/.", "/a/..", "/tmp/a\nb", "/a/../b"} {
		if err := cp.AddWorktree(t.Context(), badDir, mainSHA); err == nil {
			t.Errorf("AddWorktree(%q) succeeded", badDir)
		}
		if err := cp.RemoveWorktree(t.Context(), badDir); err == nil {
			t.Errorf("RemoveWorktree(%q) succeeded", badDir)
		}
	}
	if err := cp.AddWorktree(
		t.Context(), filepath.Join(t.TempDir(), "wt"), "short",
	); err == nil {
		t.Error("AddWorktree short SHA succeeded")
	}
	missingSHA := strings.Repeat("1", 40)
	if err := cp.AddWorktree(
		t.Context(), filepath.Join(t.TempDir(), "wt"), missingSHA,
	); err == nil {
		t.Error("AddWorktree missing commit succeeded")
	}

	// Symlink at worktree path is refused by RemoveWorktree.
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "wt-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := cp.RemoveWorktree(t.Context(), link); err == nil {
		t.Error("RemoveWorktree followed symlink")
	}

	// Non-NotExist Lstat error on blocked parent for AddWorktree & RemoveWorktree.
	blocked := t.TempDir()
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })
	blockedChild := filepath.Join(blocked, "wt")
	if err := cp.AddWorktree(t.Context(), blockedChild, mainSHA); err == nil {
		t.Error("AddWorktree in unreadable parent succeeded")
	}
	if err := cp.RemoveWorktree(t.Context(), blockedChild); err == nil {
		t.Error("RemoveWorktree in unreadable parent succeeded")
	}
	if err := removeWorktreeDir(blockedChild); err == nil {
		t.Error("removeWorktreeDir in unreadable parent succeeded")
	}
	if err := removeWorktreeDir(
		filepath.Join(t.TempDir(), "missing-parent", "wt"),
	); err != nil {
		t.Errorf("removeWorktreeDir missing parent = %v", err)
	}

	// unlockTree error paths: missing entry and closed root.
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := unlockTree(root, "nope"); err == nil {
		t.Error("unlockTree missing succeeded")
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unlockTree(root, "closed"); err == nil {
		t.Error("unlockTree closed root succeeded")
	}

	// AddWorktree with canceled context fails Commit / git worktree add.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cp.AddWorktree(
		canceled, filepath.Join(t.TempDir(), "wt-cancel"), mainSHA,
	); err == nil {
		t.Error("canceled AddWorktree succeeded")
	}

	if err := chmodDir(filepath.Join(t.TempDir(), "missing", "wt")); err == nil {
		t.Error("chmodDir missing parent succeeded")
	}
	// Use a wrapper that fails on "cat-file -t" and "worktree add".
	bin := t.TempDir()
	script := `#!/bin/sh
case " $* " in
*" worktree add "*|*" cat-file -t "*) echo "injected fail" >&2; exit 2 ;;
esac
exec "` + remote.realGit + `" "$@"
`
	if err := os.WriteFile(
		filepath.Join(bin, "git"), []byte(script), 0o755,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, _, err := cp.Repo().BlobID(
		t.Context(), Branch{Name: "origin/main", SHA: mainSHA}, "keep.txt",
	); err == nil {
		t.Error("BlobID succeeded when cat-file -t failed")
	}
	if err := cp.AddWorktree(
		t.Context(), filepath.Join(t.TempDir(), "wt-fail"), mainSHA,
	); err == nil {
		t.Error("AddWorktree succeeded when git worktree add failed")
	}
}
