// This file implements Antigravity's CLI (agy) room behind internal/ai:
// locates the installed agy binary, validates an assignment, builds its
// non-interactive flags, minimal environment, and pre-run files, and decodes
// its final JSON output envelope.

package agy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// VendorName is the configured vendor identifier for Antigravity's agy CLI.
const VendorName = "gemini"

// Size limits and file names used by Antigravity's CLI room.
const (
	MaxHookBytes   = 1 << 20
	MaxOutputBytes = 2 << 20

	systemPath       = "/usr/bin:/bin:/usr/sbin:/sbin"
	hookFileName     = "hook.sh"
	settingsFileName = "settings.json"
	formFileName     = "form.json"
	statusSuccess    = "SUCCESS"
)

// Assignment holds the inputs Program needs to prepare one agy run.
type Assignment struct {
	Model         string
	Instructions  string
	RunDir        string
	WorkDir       string
	Home          string
	TmpDir        string
	ExtraPathDirs []string
	Gate          []string
	Form          []byte
}

// File is one pre-run file returned by Program relative to RunDir.
type File struct {
	Path       string
	Data       []byte
	Executable bool
}

// Prepared holds the executable, flags, directory, environment, and pre-run
// files for one agy run.
type Prepared struct {
	Path  string
	Args  []string
	Dir   string
	Env   []string
	Files []File
}

// Outcome holds the translated report read from agy's output file.
type Outcome struct {
	Done    bool
	Failure string
	Result  json.RawMessage
	Session string
}

type rawOutput struct {
	ConversationID   string          `json:"conversation_id"`
	Status           string          `json:"status"`
	Error            string          `json:"error"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

// Program validates a, locates agy on PATH, and returns the executable, flags,
// directory, isolated environment, and private files needed to run it.
func Program(a Assignment) (Prepared, error) {
	relWork, err := validateAssignment(a)
	if err != nil {
		return Prepared{}, err
	}
	hookScript, err := renderHook(a.Gate)
	if err != nil {
		return Prepared{}, err
	}
	prog, err := findProgram()
	if err != nil {
		return Prepared{}, err
	}
	hookPath := filepath.Join(a.RunDir, hookFileName)
	settingsPath := filepath.Join(a.RunDir, settingsFileName)
	formPath := filepath.Join(a.RunDir, formFileName)
	hooksJSON, settingsJSON, err := renderHooksConfig(hookPath)
	files := []File{
		{Path: hookFileName, Data: hookScript, Executable: true},
		{Path: settingsFileName, Data: settingsJSON},
		{Path: formFileName, Data: slices.Clone(a.Form)},
		{Path: filepath.Join(relWork, ".agents", "hooks.json"), Data: hooksJSON},
	}
	return Prepared{
		Path:  prog,
		Args:  buildArgs(a.Model, settingsPath, formPath, a.Instructions),
		Dir:   a.WorkDir,
		Env:   buildEnv(prog, a.Home, a.TmpDir, a.ExtraPathDirs),
		Files: files,
	}, err
}

// Report reads fileName inside outputDir via os.OpenRoot and translates agy's
// output envelope into an Outcome.
func Report(outputDir, fileName string) (Outcome, error) {
	data, err := readPrivateFile(outputDir, fileName, MaxOutputBytes+1)
	if err != nil {
		return Outcome{}, err
	}
	return decodeReport(data)
}

func findProgram() (string, error) {
	path, err := exec.LookPath("agy")
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return "", fmt.Errorf("finding agy: %w", err)
	}
	return path, nil
}

func validateAssignment(a Assignment) (string, error) {
	paths := []string{a.RunDir, a.WorkDir, a.Home}
	if a.TmpDir != "" {
		paths = append(paths, a.TmpDir)
	}
	for _, p := range slices.Concat(paths, a.ExtraPathDirs) {
		if !validAbsPath(p) {
			return "", fmt.Errorf("agy path %q must be an absolute path", p)
		}
	}
	if strings.TrimSpace(a.Model) == "" ||
		strings.TrimSpace(a.Instructions) == "" {
		return "", errors.New("agy model and instructions are required")
	}
	if len(bytes.TrimSpace(a.Form)) == 0 {
		return "", errors.New("agy result form is required")
	}
	relWork, err := filepath.Rel(filepath.Clean(a.RunDir), filepath.Clean(a.WorkDir))
	if err != nil || relWork == ".." ||
		strings.HasPrefix(relWork, ".."+string(filepath.Separator)) {
		return "", errors.New("agy work directory must sit inside run directory")
	}
	return relWork, nil
}

func buildArgs(model, settingsFile, schemaFile, prompt string) []string {
	return []string{
		"--no-server", "--model", model, "--settings", settingsFile,
		"--output-format", "json", "--json-schema", schemaFile,
		"--disable-slash-commands", "--print", prompt,
	}
}

func buildEnv(program, home, tmpDir string, extraPathDirs []string) []string {
	env := []string{
		"HOME=" + home,
		"PATH=" + buildPath(filepath.Dir(program), extraPathDirs),
	}
	if tmpDir != "" {
		env = append(env, "TMPDIR="+tmpDir)
	}
	return env
}

func decodeReport(data []byte) (Outcome, error) {
	raw, err := decodeOneObject[rawOutput](data, MaxOutputBytes, false)
	if err != nil {
		return Outcome{}, fmt.Errorf("agy output: %w", err)
	}
	result := bytes.TrimSpace(raw.StructuredOutput)
	if len(result) == 0 || bytes.Equal(result, []byte("null")) {
		result = nil
	}
	rep := Outcome{Result: result, Session: raw.ConversationID}
	switch {
	case raw.Error != "":
		rep.Failure = "AI program error: " + raw.Error
	case raw.Status == statusSuccess:
		rep.Done = true
	case raw.Status != "":
		rep.Failure = fmt.Sprintf("AI program finished with status %q", raw.Status)
	default:
		rep.Failure = "AI program did not report success"
	}
	return rep, nil
}

func validAbsPath(path string) bool {
	return len(path) >= 2 && path[0] == '/' &&
		!strings.ContainsAny(path, "\x00\r\n")
}

func quotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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
