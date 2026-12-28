package e2e_test

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rogpeppe/go-internal/txtar"
)

// sleepCommand finds a script line that runs sleep: as the program of exec or
// exitcode, or inside what it gives a shell with -c. A condition or ! may come
// first.
var sleepCommand = regexp.MustCompile(
	`^\s*(?:\[[^\]]*\]\s*)*(?:!\s*)?(?:exec|exitcode\s+\d+)\s+` +
		`(?:(?:\S*/)?sleep(?:\s|$)|(?:\S*/)?(?:ba)?sh\s+-\w*c\s.*\bsleep\s)`,
)

// SPA-285 AC3: no end-to-end script sleeps, since a test waits for the event
// itself. A file that a script carries, such as a fake program that has to
// keep running, may.
func TestScriptsNeverSleep(t *testing.T) {
	for _, line := range sleepingLines(t, os.DirFS("testdata")) {
		t.Errorf("script sleeps: %s", line)
	}
}

// No script sleeps, so this shows that one that did would be found.
func TestSleepingScriptsAreFound(t *testing.T) {
	scripts := fstest.MapFS{
		"a.txtar": {Data: []byte("# never sleep 1\n" +
			"exec sleep 2\n" +
			"[unix] ! exec /bin/sleep 1 &\n" +
			"exitcode 0 sleep $SECONDS\n" +
			"exec sh -c 'true; sleep 1'\n" +
			"exec grep sleep log\n" +
			"stdout 'exec sleep 2'\n" +
			"-- fake --\n" +
			"exec sleep 60\n")},
		"b.txt":  {Data: []byte("  exec sleep 1\r\n")},
		"c.json": {Data: []byte("exec sleep 1\n")},
	}
	want := []string{
		"a.txtar:2: exec sleep 2",
		"a.txtar:3: [unix] ! exec /bin/sleep 1 &",
		"a.txtar:4: exitcode 0 sleep $SECONDS",
		"a.txtar:5: exec sh -c 'true; sleep 1'",
		"b.txt:1: exec sleep 1",
	}
	if got := sleepingLines(t, scripts); !slices.Equal(got, want) {
		t.Errorf("sleeping lines:\ngot  %q\nwant %q", got, want)
	}
}

// sleepingLines lists, as "script:line: text", each command in the scripts of
// dir that runs sleep. testscript runs the *.txtar and *.txt files.
func sleepingLines(t *testing.T, dir fs.FS) []string {
	t.Helper()
	var found []string
	for _, pattern := range []string{"*.txtar", "*.txt"} {
		names, err := fs.Glob(dir, pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			data, err := fs.ReadFile(dir, name)
			if err != nil {
				t.Fatal(err)
			}
			// The comment of a txtar archive is the script; its files are what
			// the script carries.
			script := string(txtar.Parse(data).Comment)
			number := 0
			for line := range strings.Lines(script) {
				number++
				line = strings.TrimRight(line, "\r\n")
				if sleepCommand.MatchString(line) {
					found = append(found,
						fmt.Sprintf("%s:%d: %s", name, number, strings.TrimSpace(line)))
				}
			}
		}
	}
	return found
}
