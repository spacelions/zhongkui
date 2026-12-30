// This file implements the ai.Adapter anti-corruption layer for Antigravity's
// CLI (agy): locates the installed agy binary, validates an assignment, builds
// its non-interactive flags, minimal environment, and pre-run files, and
// decodes its final JSON output envelope into zk's Report.

package agy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// VendorName is the configured vendor identifier for Antigravity's agy CLI.
const VendorName = "gemini"

const (
	hookFileName     = "hook.sh"
	settingsFileName = "settings.json"
	formFileName     = "form.json"
	statusSuccess    = "SUCCESS"
)

type rawOutput struct {
	ConversationID   string          `json:"conversation_id"`
	Status           string          `json:"status"`
	Error            string          `json:"error"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

// Client implements ai.Adapter for Antigravity's agy CLI.
type Client struct{}

var _ ai.Adapter = Client{}

// New returns a Client for Antigravity's agy CLI.
func New() Client { return Client{} }

// Name returns the configured vendor identifier ("gemini").
func (Client) Name() string { return VendorName }

// Prepare validates a, locates agy on PATH, and returns the executable, flags,
// directory, isolated environment, and private files needed to run it.
func (Client) Prepare(a ai.Assignment) (ai.Program, error) {
	relWork, err := validateAssignment(a)
	if err != nil {
		return ai.Program{}, err
	}
	hookScript, err := renderHook(a.Gate)
	if err != nil {
		return ai.Program{}, err
	}
	prog, err := findProgram()
	if err != nil {
		return ai.Program{}, err
	}
	hookPath := filepath.Join(a.RunDir, hookFileName)
	settingsPath := filepath.Join(a.RunDir, settingsFileName)
	formPath := filepath.Join(a.RunDir, formFileName)
	hooksJSON, settingsJSON, err := renderHooksConfig(hookPath)
	files := []ai.File{
		{Path: hookFileName, Data: hookScript, Executable: true},
		{Path: settingsFileName, Data: settingsJSON},
		{Path: formFileName, Data: slices.Clone(a.Form)},
		{Path: filepath.Join(relWork, ".agents", "hooks.json"), Data: hooksJSON},
	}
	return ai.Program{
		Path:  prog,
		Args:  buildArgs(a.Model, settingsPath, formPath, a.Instructions),
		Dir:   a.WorkDir,
		Env:   buildEnv(prog, a.Home, a.TmpDir, a.ExtraPathDirs),
		Files: files,
	}, err
}

// ReadReport reads fileName inside outputDir via os.OpenRoot and translates
// agy's output envelope into zk's Report.
func (Client) ReadReport(outputDir, fileName string) (ai.Report, error) {
	data, err := ai.ReadPrivateFile(outputDir, fileName, ai.MaxOutputBytes+1)
	if err != nil {
		return ai.Report{}, err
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

func validateAssignment(a ai.Assignment) (string, error) {
	paths := []string{a.RunDir, a.WorkDir, a.Home}
	if a.TmpDir != "" {
		paths = append(paths, a.TmpDir)
	}
	for _, p := range slices.Concat(paths, a.ExtraPathDirs) {
		if _, err := sharedkernel.ParseAbsPath(p); err != nil {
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
		"PATH=" + ai.BuildPath(filepath.Dir(program), extraPathDirs),
	}
	if tmpDir != "" {
		env = append(env, "TMPDIR="+tmpDir)
	}
	return env
}

func decodeReport(data []byte) (ai.Report, error) {
	raw, err := ai.DecodeOneObject[rawOutput](data, ai.MaxOutputBytes, false)
	if err != nil {
		return ai.Report{}, fmt.Errorf("agy output: %w", err)
	}
	result := bytes.TrimSpace(raw.StructuredOutput)
	if len(result) == 0 || bytes.Equal(result, []byte("null")) {
		result = nil
	}
	rep := ai.Report{Result: result, Session: raw.ConversationID}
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
