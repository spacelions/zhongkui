package launchd

import (
	"context"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spacelions/zhongkui/internal/daemon"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// agent is the adapter of these tests, ready as its zero value, and tools
// are the installed tools whose folders they have go on PATH.
var (
	agent Agent
	tools = []string{"gh", "agy", "nix", "git"}
)

// TestMain puts the fake launchctl first on PATH before any test runs, so none
// can start a real agent.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}

// workDir gives the fakes a directory of the test's own.
func workDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("WORK", dir)
	return dir
}

// calls returns what the fake launchctl noted, with the user's ID as UID.
func calls(t *testing.T, work string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(work, "launchctl.log"))
	if err != nil {
		t.Fatal(err)
	}
	uid := "gui/" + strconv.Itoa(os.Getuid())
	text := strings.ReplaceAll(strings.TrimSpace(string(data)), uid, "UID")
	return strings.Split(text, "\n")
}

// waitFor waits until the file at path holds want.
func waitFor(t *testing.T, path, want string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s holds %q, not %q: %v", path, data, want, err)
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// program writes a program that notes its arguments, HOME and PATH in the file
// that it returns, and then stays.
func program(t *testing.T, dir string) (string, string) {
	t.Helper()
	path := filepath.Join(dir, "a <zk> & \"co\" 'x'")
	noted := filepath.Join(dir, "noted")
	script := "#!/bin/sh\necho \"$* HOME=$HOME\" >> '" + noted + "'\n" +
		"echo to-the-log >&2\nexec sleep 100\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, noted
}

// TestStartAndStop checks that Start writes an agent's file that only the user
// can read, with every value escaped, that launchd runs it, and that Stop ends
// it and takes the file away.
func TestStartAndStop(t *testing.T) {
	work := workDir(t)
	home := filepath.Join(t.TempDir(), "a <home> & more")
	zk, noted := program(t, t.TempDir())
	log := filepath.Join(home, "Library", "Logs", "zk", "service.log")
	t.Cleanup(func() {
		if err := agent.Stop(context.Background(), home); err != nil {
			t.Error(err)
		}
	})
	service := daemon.Program{
		Path: zk, Args: []string{"dashboard", "run"}, Home: home,
		Tools: tools, Log: log,
	}
	if err := agent.Start(t.Context(), service); err != nil {
		t.Fatal(err)
	}
	waitFor(t, noted, "dashboard run HOME="+home)
	waitFor(t, log, "to-the-log")
	file := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Error("the agent's file:", info, err)
	}
	logs, err := os.Stat(filepath.Dir(log))
	if err != nil || logs.Mode().Perm() != 0o700 {
		t.Error("the log's folder:", logs, err)
	}
	checkAgent(t, file, []string{
		label, zk, "dashboard", "run", home,
		path(tools), log,
	})
	if err := agent.Stop(t.Context(), home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Error("the agent's file is still there:", err)
	}
	got := calls(t, work)
	want := []string{
		"bootout UID/" + label, "bootstrap UID " + file, "bootout UID/" + label,
	}
	// Stopping asks until launchd has nothing of that name.
	if len(got) < 4 || !slices.Equal(slices.Compact(got), want) {
		t.Error("launchctl got", got)
	}
}

// TestStartEscapesArguments checks that the program's arguments are escaped in
// the agent's file, as every other value is.
func TestStartEscapesArguments(t *testing.T) {
	launchctlAnswers(t, "[ $1 = bootout ] && exit 3\nexit 0\n")
	home := t.TempDir()
	service := daemon.Program{
		Path: "/zk", Args: []string{"<run>", "a & b", `"q" 'x'`}, Home: home,
		Tools: tools, Log: filepath.Join(home, "log"),
	}
	if err := agent.Start(t.Context(), service); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	checkAgent(t, file, []string{
		label, "/zk", "<run>", "a & b", `"q" 'x'`, home, path(tools),
		service.Log,
	})
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, escaped := range []string{
		"<string>&lt;run&gt;</string>", "<string>a &amp; b</string>",
		"<string>&#34;q&#34; &#39;x&#39;</string>",
	} {
		if !strings.Contains(string(data), escaped) {
			t.Errorf("the agent's file has no %s:\n%s", escaped, data)
		}
	}
	if err := agent.Stop(t.Context(), home); err != nil {
		t.Fatal(err)
	}
}

// checkAgent checks that file is XML whose strings are want, and that it keeps
// the program running and its files private.
func checkAgent(t *testing.T, file string, want []string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var agent struct {
		Strings []string `xml:"dict>string"`
		Args    []string `xml:"dict>array>string"`
		Env     []string `xml:"dict>dict>string"`
		Umask   int      `xml:"dict>integer"`
	}
	if err := xml.Unmarshal(data, &agent); err != nil {
		t.Fatal(err)
	}
	got := slices.Concat(agent.Strings[:1], agent.Args, agent.Env,
		agent.Strings[1:])
	if !slices.Equal(got, want) || agent.Umask != 0o077 ||
		!strings.Contains(string(data), "<key>KeepAlive</key>\n  <true/>") {
		t.Errorf("the agent's file:\n%s\nwant %q", data, want)
	}
}

// TestPath checks that gh, agy, nix and git folders are discovered in order,
// deduplicated, skip system folders, and ignore missing or relative entries.
func TestPath(t *testing.T) {
	ghDir := t.TempDir()
	agyDir := t.TempDir()
	nixDir := t.TempDir()
	gitDir := t.TempDir()
	for name, dir := range map[string]string{
		"gh": ghDir, "agy": agyDir, "nix": nixDir, "git": gitDir,
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", strings.Join([]string{
		ghDir, agyDir, nixDir, gitDir, systemPath,
	}, string(os.PathListSeparator)))
	want := strings.Join(
		[]string{ghDir, agyDir, nixDir, gitDir, systemPath}, ":",
	)
	if got := path(tools); got != want {
		t.Errorf("all tools path() = %q, want %q", got, want)
	}

	// Shared folder is deduplicated and system folder is not repeated.
	shared := t.TempDir()
	for _, name := range []string{"gh", "agy"} {
		p := filepath.Join(shared, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", shared+":"+systemPath)
	if got, want := path(tools), shared+":"+systemPath; got != want {
		t.Errorf("dedup path() = %q, want %q", got, want)
	}

	// Empty PATH or relative "." directory yields systemPath alone.
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	if got := path(tools); got != systemPath {
		t.Errorf("without tools: %q", got)
	}
	t.Chdir(empty)
	if err := os.WriteFile("gh", []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", ".")
	if got := path(tools); got != systemPath {
		t.Errorf("with gh in current folder: %q", got)
	}
}

// launchctlAnswers puts a fake launchctl first on PATH that runs script.
func launchctlAnswers(t *testing.T, script string) {
	t.Helper()
	testutil.FakeProgram(t, "launchctl", "#!/bin/sh\n"+script)
}

// TestStopRepeats checks that Stop asks again after 0 and after 36, until
// launchd says 3.
func TestStopRepeats(t *testing.T) {
	work := workDir(t)
	launchctlAnswers(t, `echo "$*" >> "$WORK/launchctl.log"
case $(wc -l < "$WORK/launchctl.log") in
*1) exit 0 ;;
*2) exit 36 ;;
*) exit 3 ;;
esac
`)
	if err := agent.Stop(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, work); len(got) != 3 {
		t.Error("launchctl got", got)
	}
}

// TestLaunchctlFails checks the errors for a launchctl that refuses, or is
// missing, and for an agent that cannot be written.
func TestLaunchctlFails(t *testing.T) {
	home := t.TempDir()
	service := daemon.Program{
		Path: "/zk", Home: home, Log: filepath.Join(home, "l", "log"),
	}
	refuses := func(t *testing.T, err error, want string) {
		t.Helper()
		if err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	launchctlAnswers(t, "echo no such luck >&2\nexit 5\n")
	const words = "launchctl: exit code 5: no such luck"
	const stopping = "stopping zk's background service: "
	refuses(t, agent.Stop(t.Context(), home), stopping+words)
	refuses(t, agent.Start(t.Context(), service), stopping+words)
	launchctlAnswers(t, "[ $1 = bootout ] && exit 3\n"+
		"echo no such luck >&2\nexit 5\n")
	refuses(t, agent.Start(t.Context(), service),
		"starting zk's background service: "+words)
	// No file is left for launchd to load at the next login.
	_, err := os.Stat(filepath.Join(home,
		"Library", "LaunchAgents", label+".plist"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Error("the agent's file is left:", err)
	}
	// The log was made before launchd was asked, for its owner only.
	log, err := os.Stat(service.Log)
	if err != nil || log.Mode().Perm() != 0o600 {
		t.Error("the log:", log, err)
	}
	service.Log = "/dev/null/zk/service.log"
	err = agent.Start(t.Context(), service)
	if err == nil || !strings.HasPrefix(err.Error(),
		"writing the agent of zk's background service: ") {
		t.Error(err)
	}
	const notSet = "HOME is not set"
	for _, bad := range []string{"", "home"} {
		err := agent.Stop(t.Context(), bad)
		if err == nil || !strings.HasPrefix(err.Error(), notSet) {
			t.Error(bad, err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	err = agent.Stop(t.Context(), home)
	if err == nil || !strings.Contains(err.Error(), "executable file not") {
		t.Error("without launchctl:", err)
	}
}

// TestUnwritable checks that an agent's folder or file that cannot be written
// is an error.
func TestUnwritable(t *testing.T) {
	workDir(t)
	launchctlAnswers(t, "[ $1 = bootout ] && exit 3\nexit 0\n")
	home := t.TempDir()
	service := daemon.Program{
		Path: "/zk", Home: home, Log: filepath.Join(home, "log"),
	}
	agents := filepath.Join(home, "Library", "LaunchAgents")
	err := os.Mkdir(filepath.Dir(agents), 0o700)
	if err == nil {
		err = os.Mkdir(agents, 0o500)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.Start(t.Context(), service); err == nil {
		t.Error("wrote into a folder that takes no file")
	}
	if err := write(filepath.Join(home, "none"), "x", ""); err == nil {
		t.Error("wrote into no folder")
	}
	// A folder with a file in it stands where the agent's file goes, and
	// cannot be taken away.
	if err := os.Chmod(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(agents, label+".plist", "in")
	if err := os.MkdirAll(in, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := agent.Stop(t.Context(), home); err == nil {
		t.Error("removed a folder that is not empty")
	}
}

// TestStopGivesUp checks that Stop gives up after 30 seconds.
func TestStopGivesUp(t *testing.T) {
	home := t.TempDir()
	launchctlAnswers(t, "exit 36\n")
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		err := agent.Stop(t.Context(), home)
		want := "stopping zk's background service: " +
			"launchd still has it after 30s"
		if took := time.Since(start); err == nil || err.Error() != want ||
			took != stopWithin {
			t.Error(err, "after", took)
		}
	})
}

// TestStartRefusesEscapingLogSymlink checks that Start refuses both a symlink
// to an existing outside file and a dangling escaping symlink, naming the log
// file, writing no agent plist, calling no bootstrap, and leaving the target
// file's mode and contents untouched.
func TestStartRefusesEscapingLogSymlink(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.txt")
	const wantContent = "untouched\n"
	if err := os.WriteFile(outside, []byte(wantContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o644); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(t.TempDir(), "dangling.txt")

	for name, target := range map[string]string{
		"existing": outside,
		"dangling": dangling,
	} {
		t.Run(name, func(t *testing.T) {
			work := workDir(t)
			launchctlAnswers(t, "echo \"$*\" >> \"$WORK/launchctl.log\"\n"+
				"[ $1 = bootout ] && exit 3\nexit 0\n")
			home := t.TempDir()
			logPath := filepath.Join(
				home, "Library", "Logs", "zk", "service.log",
			)
			if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, logPath); err != nil {
				t.Fatal(err)
			}
			service := daemon.Program{
				Path: "/zk", Args: []string{"dashboard", "run"}, Home: home,
				Tools: tools, Log: logPath,
			}
			err := agent.Start(t.Context(), service)
			if err == nil || !strings.Contains(err.Error(), logPath) {
				t.Fatalf("Start err = %v, want error naming %s", err, logPath)
			}
			plistFile := filepath.Join(
				home, "Library", "LaunchAgents", label+".plist",
			)
			if _, statErr := os.Stat(plistFile); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("agent plist exists after refusal: %v", statErr)
			}
			if got := calls(t, work); slices.ContainsFunc(got, func(c string) bool {
				return strings.HasPrefix(c, "bootstrap ")
			}) {
				t.Errorf("launchctl bootstrap called: %v", got)
			}
			if target == outside {
				info, err := os.Stat(outside)
				if err != nil || info.Mode().Perm() != 0o644 {
					t.Errorf("outside mode changed: %v, %v", info, err)
				}
				data, err := os.ReadFile(outside)
				if err != nil || string(data) != wantContent {
					t.Errorf("outside content = %q, %v", data, err)
				}
			} else if _, err := os.Stat(dangling); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("dangling target was created: %v", err)
			}
		})
	}
}
