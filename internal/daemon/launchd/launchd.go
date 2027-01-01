// Package launchd is internal/daemon's adapter for macOS's launchd, which
// keeps zk's background service running, starting it again when it ends,
// until it is told to stop. It writes the agent's file and calls launchctl
// with the daemon.Program it is handed, and decides nothing about when to,
// what the service runs or which tools it needs.
//
// The agent runs the program with its arguments, with HOME and a PATH of the
// system's folders after the folders of the installed tools it is handed,
// since launchd passes on nothing from the shell. Both are written down when
// the agent is started, so after one of those tools or the program moves it
// has to be stopped and started again.
package launchd

import (
	"context"
	"embed"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/spacelions/zhongkui/internal/daemon"
)

// label is the agent's name, which its file and launchctl know it by.
const label = "com.spacelions.zk"

// stopWithin is how long launchd may take to stop the agent.
const stopWithin = 30 * time.Second

// The exit codes of launchctl bootout that Stop knows: the agent is not loaded,
// and it is still being stopped.
const (
	noSuchProcess = 3
	inProgress    = 36
)

// systemPath is where macOS's own programs are.
const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// Agent keeps zk's background service running through launchd, and stops it.
// It is ready as its zero value.
type Agent struct{}

// templates holds the template of the agent's file.
//
//go:embed agent.plist.tmpl
var templates embed.FS

// plist is the text of the agent's file.
var plist = template.Must(template.New("agent.plist.tmpl").
	Funcs(template.FuncMap{"xml": escaped}).
	ParseFS(templates, "agent.plist.tmpl"))

// escaped returns text as it is written inside an element of XML.
func escaped(text string) (string, error) {
	var b strings.Builder
	err := xml.EscapeText(&b, []byte(text))
	return b.String(), err
}

// path returns the service's PATH: the deduplicated folders of the installed
// tools (when found at absolute paths outside systemPath), in their order,
// followed by the system folders.
func path(tools []string) string {
	system := strings.Split(systemPath, ":")
	var dirs []string
	for _, tool := range tools {
		found, err := exec.LookPath(tool)
		if err != nil || !filepath.IsAbs(found) {
			continue
		}
		dir := filepath.Dir(found)
		if slices.Contains(dirs, dir) || slices.Contains(system, dir) {
			continue
		}
		dirs = append(dirs, dir)
	}
	return strings.Join(append(dirs, system...), ":")
}

// ownerOnly makes the file at path readable by its owner only, making an empty
// one when none is there. One that another start makes meanwhile is not cut.
// os.OpenRoot confines both operations to the log's folder so a symlink cannot
// reach outside it.
func ownerOnly(path string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("log file %s: %w", path, err)
	}
	name := filepath.Base(path)
	err = root.Chmod(name, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		var file *os.File
		file, err = root.OpenFile(name,
			os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			err = file.Close()
		}
	}
	if err = errors.Join(err, root.Close()); err != nil {
		return fmt.Errorf("log file %s: %w", path, err)
	}
	return nil
}

// Start stops the agent that runs, if one does, and starts one that runs
// program. When launchd does not take it, its file is taken away again.
func (a Agent) Start(ctx context.Context, program daemon.Program) error {
	if err := a.Stop(ctx, program.Home); err != nil {
		return err
	}
	var text strings.Builder
	err := plist.Execute(&text, struct {
		Label, Program string
		Args           []string
		Home, Path     string
		Log            string
	}{
		label, program.Path, program.Args,
		program.Home, path(program.Tools), program.Log,
	})
	if err == nil {
		err = os.MkdirAll(filepath.Dir(program.Log), 0o700)
	}
	if err == nil {
		// launchd opens the log before the program runs: it makes a missing
		// one with mode 0644, and keeps the mode of one that is there.
		err = ownerOnly(program.Log)
	}
	agents := agentsFolder(program.Home)
	if err == nil {
		err = os.MkdirAll(agents, 0o700)
	}
	if err == nil {
		err = write(agents, label+".plist", text.String())
	}
	if err != nil {
		return fmt.Errorf("writing the agent of zk's background service: %w",
			err)
	}
	file := filepath.Join(agents, label+".plist")
	code, words, err := launchctl(ctx, "bootstrap", domain(), file)
	if err == nil && code != 0 {
		err = fmt.Errorf("launchctl: exit code %d: %s", code, words)
	}
	if err != nil {
		// launchd would load a file that is left at the next login.
		return fmt.Errorf("starting zk's background service: %w",
			errors.Join(err, os.Remove(file)))
	}
	return nil
}

// Stop stops zk's agent, and returns once it has ended. launchd knows the agent
// by its label, com.spacelions.zk, in the domain of the user that runs zk,
// gui/<uid>, and not by home: home says only where the agent's file is, in
// Library/LaunchAgents, which Stop takes away so that the agent stays stopped.
// So a temporary HOME does not keep the user's real agent safe: only a
// stand-in launchctl first on PATH does.
func (Agent) Stop(ctx context.Context, home string) error {
	if !filepath.IsAbs(home) {
		return errors.New("HOME is not set to an absolute path: zk keeps " +
			"its background service's agent in the user's Library")
	}
	err := bootOut(ctx)
	if err == nil {
		err = os.Remove(filepath.Join(agentsFolder(home), label+".plist"))
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	if err != nil {
		return fmt.Errorf("stopping zk's background service: %w", err)
	}
	return nil
}

// bootOut tells launchd to stop the agent until it says that it has none.
func bootOut(ctx context.Context) error {
	ctx, cancel := context.WithTimeoutCause(ctx, stopWithin,
		fmt.Errorf("launchd still has it after %v", stopWithin))
	defer cancel()
	for {
		code, words, err := launchctl(ctx, "bootout", domain()+"/"+label)
		switch {
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case err != nil:
			return err
		case code == noSuchProcess:
			return nil
		case code == inProgress:
			<-time.After(50 * time.Millisecond)
		case code != 0:
			return fmt.Errorf("launchctl: exit code %d: %s", code, words)
		}
	}
}

// launchctl runs launchctl, and returns its exit code and what it said.
func launchctl(ctx context.Context, args ...string) (int, string, error) {
	out, err := exec.CommandContext(ctx, "launchctl", args...).CombinedOutput()
	words := strings.TrimSpace(string(out))
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), words, nil
	}
	return 0, words, err
}

// domain is launchd's name for the user's own agents.
func domain() string {
	return "gui/" + strconv.Itoa(os.Getuid())
}

// agentsFolder is where the user's agents are.
func agentsFolder(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents")
}

// write writes text to the file name in dir, which only the user may read.
func write(dir, name, text string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	return errors.Join(
		root.WriteFile(name, []byte(text), 0o600), root.Close(),
	)
}
