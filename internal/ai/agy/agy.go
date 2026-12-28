// This file implements the ai.Vendor client for Antigravity's CLI (agy):
// locates the installed agy binary, validates invocation paths, builds its
// non-interactive flags and minimal environment, launches it via
// ai.StartSession, and decodes its final JSON output envelope.

package agy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
)

// VendorName is the configured vendor identifier for Antigravity's agy CLI.
const VendorName = "gemini"

// Client implements ai.Vendor for Antigravity's agy CLI.
type Client struct{}

var _ ai.Vendor = Client{}

// New returns a Client for Antigravity's agy CLI.
func New() Client { return Client{} }

// Name returns the configured vendor identifier ("gemini").
func (Client) Name() string { return VendorName }

// FindProgram locates the agy executable on PATH and returns its absolute path.
func (Client) FindProgram() (string, error) {
	path, err := exec.LookPath("agy")
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return "", fmt.Errorf("finding agy: %w", err)
	}
	return path, nil
}

// ConversationOutputRoot returns the directory under home where agy CLI stores
// per-session conversation output and artifact files.
func (Client) ConversationOutputRoot(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "brain")
}

// ValidateInvocation checks inv and verifies that inv.Program is executable.
func (Client) ValidateInvocation(inv ai.Invocation) error {
	return ValidateInvocation(inv)
}

// ValidateInvocation checks inv and verifies that inv.Program is executable.
func ValidateInvocation(inv ai.Invocation) error {
	paths := []string{
		inv.Program, inv.Workspace, inv.SettingsFile, inv.SchemaFile, inv.Home,
	}
	if inv.TmpDir != "" {
		paths = append(paths, inv.TmpDir)
	}
	for _, p := range slices.Concat(paths, inv.ExtraPathDirs) {
		if !ai.ValidAbsPath(p) {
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
func Args(inv ai.Invocation) []string {
	return []string{
		"--no-server", "--model", inv.Model, "--settings", inv.SettingsFile,
		"--output-format", "json", "--json-schema", inv.SchemaFile,
		"--disable-slash-commands", "--print", inv.Prompt,
	}
}

// Env builds an explicit minimal environment without reading host variables.
func Env(inv ai.Invocation) []string {
	env := []string{
		"HOME=" + inv.Home,
		"PATH=" + ai.BuildPath(filepath.Dir(inv.Program), inv.ExtraPathDirs),
	}
	if inv.TmpDir != "" {
		env = append(env, "TMPDIR="+inv.TmpDir)
	}
	return env
}

// Start validates inv and launches agy inside a waiting independent session.
func (Client) Start(
	ctx context.Context, inv ai.Invocation, runID, outputDir string,
) (*ai.PendingSession, error) {
	if err := ValidateInvocation(inv); err != nil {
		return nil, err
	}
	return ai.StartSession(ctx, ai.SessionSpec{
		RunID: runID, Program: inv.Program, Args: Args(inv),
		Dir: inv.Workspace, OutputDir: outputDir, Env: Env(inv),
	})
}

// DecodeOutput parses a single JSON object emitted by agy --output-format json.
func DecodeOutput(data []byte) (ai.Output, error) {
	out, err := ai.DecodeOneObject[ai.Output](data, ai.MaxOutputBytes, false)
	if err != nil {
		return ai.Output{}, fmt.Errorf("agy output: %w", err)
	}
	s := bytes.TrimSpace(out.StructuredOutput)
	if len(s) == 0 || bytes.Equal(s, []byte("null")) {
		s = nil
	}
	out.StructuredOutput = s
	return out, nil
}

// ReadOutput reads OutFile from outputDir via os.OpenRoot and decodes it.
func (Client) ReadOutput(outputDir string) (ai.Output, error) {
	data, err := ai.ReadPrivateFile(outputDir, ai.OutFile, ai.MaxOutputBytes+1)
	if err != nil {
		return ai.Output{}, err
	}
	return DecodeOutput(data)
}
