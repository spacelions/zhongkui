// This file prepares a single non-interactive agy run in a bare environment,
// locates the installed agy binary, reads back its final JSON reply and exit
// record, and opens every private run file inside the output folder through
// os.OpenRoot.

package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The private files created inside a run's output directory and size limits.
const (
	OutFile   = "out.json"
	ErrFile   = "err.txt"
	EndedFile = "ended"

	endedPartFile  = "ended.part"
	systemPath     = "/usr/bin:/bin:/usr/sbin:/sbin"
	maxOutputBytes = 2 << 20
	maxEndedBytes  = 4096
)

var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Invocation describes one non-interactive agy review run.
type Invocation struct {
	Program, Model, Workspace, SettingsFile, SchemaFile string
	Prompt, Home, TmpDir                                string
	ExtraPathDirs                                       []string
}

// Output is the final JSON envelope emitted by agy --output-format json.
type Output struct {
	ConversationID   string          `json:"conversation_id"`
	Status           string          `json:"status"`
	Error            string          `json:"error"`
	Response         string          `json:"response"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

// EndedRecord is the exit metadata atomically recorded by the wrapper.
type EndedRecord struct {
	RunID    string    `json:"run_id"`
	ExitCode int       `json:"exit_code"`
	EndedAt  time.Time `json:"ended_at"`
}

// SessionSpec configures one independent waiting review session.
type SessionSpec struct {
	RunID, Program, Dir, OutputDir string
	Args, Env                      []string
}

// FindProgram locates the agy executable on PATH and returns its absolute path.
func FindProgram() (string, error) {
	path, err := exec.LookPath("agy")
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return "", fmt.Errorf("finding agy: %w", err)
	}
	return path, nil
}

// Succeeded reports whether agy's envelope reported a clean success.
func (o Output) Succeeded() bool {
	return o.Status == "SUCCESS" && o.Error == ""
}

// Validate checks inv and verifies that inv.Program exists and is executable.
func (inv Invocation) Validate() error {
	paths := []string{
		inv.Program, inv.Workspace, inv.SettingsFile, inv.SchemaFile, inv.Home,
	}
	if inv.TmpDir != "" {
		paths = append(paths, inv.TmpDir)
	}
	for _, p := range slices.Concat(paths, inv.ExtraPathDirs) {
		if !validAbsPath(p) {
			return fmt.Errorf("agy path %q must be an absolute path", p)
		}
	}
	if strings.TrimSpace(inv.Model) == "" ||
		strings.TrimSpace(inv.Prompt) == "" {
		return errors.New("agy model and prompt are required")
	}
	if _, err := exec.LookPath(inv.Program); err != nil {
		return fmt.Errorf("agy program %q is not executable: %w",
			inv.Program, err)
	}
	return nil
}

// Args returns the non-interactive agy command-line arguments for inv.
func (inv Invocation) Args() []string {
	return []string{
		"--no-server", "--model", inv.Model, "--settings", inv.SettingsFile,
		"--output-format", "json", "--json-schema", inv.SchemaFile,
		"--disable-slash-commands", "--print", inv.Prompt,
	}
}

// Env builds an explicit minimal environment without reading host variables.
func (inv Invocation) Env() []string {
	env := []string{
		"HOME=" + inv.Home,
		"PATH=" + buildPath(filepath.Dir(inv.Program), inv.ExtraPathDirs),
	}
	if inv.TmpDir != "" {
		env = append(env, "TMPDIR="+inv.TmpDir)
	}
	return env
}

// Start validates inv and launches agy inside a waiting independent session.
func Start(
	ctx context.Context, inv Invocation, runID, outputDir string,
) (*PendingSession, error) {
	if err := inv.Validate(); err != nil {
		return nil, err
	}
	return StartSession(ctx, SessionSpec{
		RunID: runID, Program: inv.Program, Args: inv.Args(),
		Dir: inv.Workspace, OutputDir: outputDir, Env: inv.Env(),
	})
}

// DecodeOutput parses a single JSON object emitted by agy --output-format json.
func DecodeOutput(data []byte) (Output, error) {
	out, err := decodeOneObject[Output](data, maxOutputBytes, false)
	if err != nil {
		return Output{}, fmt.Errorf("agy output: %w", err)
	}
	s := bytes.TrimSpace(out.StructuredOutput)
	if len(s) == 0 || bytes.Equal(s, []byte("null")) {
		s = nil
	}
	out.StructuredOutput = s
	return out, nil
}

// ReadOutput reads OutFile from outputDir via os.OpenRoot and decodes it.
func ReadOutput(outputDir string) (Output, error) {
	data, err := readPrivateFile(outputDir, OutFile, maxOutputBytes+1)
	if err != nil {
		return Output{}, err
	}
	return DecodeOutput(data)
}

// ReadEnded reads and validates the wrapper's atomic ended record for
// expectedRunID inside outputDir. When no ended file exists yet, ok is false.
func ReadEnded(outputDir, expectedRunID string) (EndedRecord, bool, error) {
	data, err := readPrivateFile(outputDir, EndedFile, maxEndedBytes+1)
	if errors.Is(err, fs.ErrNotExist) {
		return EndedRecord{}, false, nil
	}
	if err != nil {
		return EndedRecord{}, false, err
	}
	rec, err := decodeOneObject[EndedRecord](data, maxEndedBytes, true)
	if err != nil {
		return EndedRecord{}, true, fmt.Errorf("ended record: %w", err)
	}
	if rec.RunID == "" || rec.RunID != expectedRunID || rec.EndedAt.IsZero() {
		return EndedRecord{}, true,
			errors.New("ended record run ID or timestamp is invalid")
	}
	return rec, true, nil
}

func decodeOneObject[T any](
	data []byte, limit int, strict bool,
) (T, error) {
	var zero T
	if len(data) > limit {
		return zero, errors.New("exceeds size limit")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return zero, errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if strict {
		dec.DisallowUnknownFields()
	}
	var value T
	if err := dec.Decode(&value); err != nil {
		return zero, err
	}
	if !errors.Is(dec.Decode(new(any)), io.EOF) {
		return zero, errors.New("trailing data")
	}
	return value, nil
}

func validateSessionSpec(spec SessionSpec) error {
	if !runIDPattern.MatchString(spec.RunID) {
		return fmt.Errorf("invalid run ID %q", spec.RunID)
	}
	for _, p := range [3]string{spec.Program, spec.Dir, spec.OutputDir} {
		if !validAbsPath(p) {
			return fmt.Errorf("session path %q must be an absolute path", p)
		}
	}
	if spec.Env == nil {
		return errors.New("session environment must be explicitly set")
	}
	for _, entry := range spec.Env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GITHUB_TOKEN", "GH_TOKEN", "GITHUB_ENTERPRISE_TOKEN",
			"GH_ENTERPRISE_TOKEN", "LINEAR_API_KEY":
			return fmt.Errorf("forbidden secret %s in session environment", name)
		}
	}
	return nil
}

func buildPath(programDir string, extra []string) string {
	dirs := slices.Concat(
		[]string{programDir}, extra, strings.Split(systemPath, ":"),
	)
	var parts []string
	for _, dir := range dirs {
		if dir != "" && !slices.Contains(parts, dir) {
			parts = append(parts, dir)
		}
	}
	return strings.Join(parts, ":")
}

func readPrivateFile(dir, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(file, limit))
	return data, errors.Join(readErr, file.Close(), root.Close())
}

func openRunFiles(outputDir string) (outF, errF, partF *os.File, err error) {
	if err = os.MkdirAll(outputDir, 0o700); err != nil {
		return nil, nil, nil, err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, nil, nil, err
	}
	const flags = os.O_CREATE | os.O_EXCL | os.O_WRONLY
	outF, err = root.OpenFile(OutFile, flags, 0o600)
	if err == nil {
		errF, err = root.OpenFile(ErrFile, flags, 0o600)
	}
	if err == nil {
		partF, err = root.OpenFile(endedPartFile, flags, 0o600)
	}
	closeRoot := root.Close()
	if err != nil {
		return nil, nil, nil, errors.Join(
			err, closeIf(outF), closeIf(errF), closeIf(partF), closeRoot,
		)
	}
	return outF, errF, partF, closeRoot
}

func closeIf(f *os.File) error {
	if f == nil {
		return nil
	}
	return f.Close()
}
