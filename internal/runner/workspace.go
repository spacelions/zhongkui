// Generic run workspace and file layout helpers for AI steps: creates private
// owner-only cache and log directories, copies pinned zk, writes material and
// control files via os.OpenRoot, validates run-owned paths, and cleans up run
// cache directories without following symlinks.

package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/sandbox"
)

// Paths holds every private directory and control file path for one AI run.
type Paths struct {
	RunDir       string
	WorkspaceDir string
	CheckoutDir  string
	MaterialDir  string
	ScratchDir   string
	VendorTmpDir string
	OutputDir    string
	ZKPath       string
	GatePath     string
	HookPath     string
	SettingsPath string
	FormPath     string
	ResultPath   string
}

// RunsRoot is where zk stores per-run private workspaces, worktrees,
// materials, control files and scratch directories.
func RunsRoot(home string) string {
	return filepath.Join(home, "Library", "Caches", "zk", "runs")
}

// LogsRoot is where zk retains private run outputs and exit records.
func LogsRoot(home string) string {
	return filepath.Join(home, "Library", "Logs", "zk", "runs")
}

// IsRunOwnedPath reports whether path is a clean absolute path inside one run
// directory under RunsRoot(home).
func IsRunOwnedPath(home, path string) bool {
	if !filepath.IsAbs(home) || !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(RunsRoot(home)), path)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	return validSegment(first)
}

// MakePaths computes the private paths for runID under home.
func MakePaths(home, runID string) Paths {
	runDir := filepath.Join(RunsRoot(home), runID)
	return Paths{
		RunDir:       runDir,
		WorkspaceDir: filepath.Join(runDir, "workspace"),
		CheckoutDir:  filepath.Join(runDir, "checkout"),
		MaterialDir:  filepath.Join(runDir, "material"),
		ScratchDir:   filepath.Join(runDir, "tmp"),
		VendorTmpDir: filepath.Join(runDir, "vendor-tmp"),
		OutputDir:    filepath.Join(LogsRoot(home), runID),
		ZKPath:       filepath.Join(runDir, "zk"),
		GatePath:     filepath.Join(runDir, "gate.json"),
		HookPath:     filepath.Join(runDir, "hook.sh"),
		SettingsPath: filepath.Join(runDir, "settings.json"),
		FormPath:     filepath.Join(runDir, "form.json"),
		ResultPath:   filepath.Join(runDir, "result.json"),
	}
}

// SetupWorkspace creates the owner-only cache and log directories for runID
// under home through os.OpenRoot.
func SetupWorkspace(home, runID string) (Paths, error) {
	if !filepath.IsAbs(home) || !validSegment(runID) {
		return Paths{}, errors.New(
			"workspace requires absolute home and valid run ID",
		)
	}
	paths := MakePaths(home, runID)
	root, err := os.OpenRoot(home)
	if err != nil {
		return Paths{}, fmt.Errorf("opening home directory: %w", err)
	}
	relDirs := []string{
		filepath.Join("Library", "Caches", "zk", "runs", runID, "workspace",
			".agents"),
		filepath.Join("Library", "Caches", "zk", "runs", runID, "material"),
		filepath.Join("Library", "Caches", "zk", "runs", runID, "tmp"),
		filepath.Join("Library", "Caches", "zk", "runs", runID, "vendor-tmp"),
		filepath.Join("Library", "Logs", "zk", "runs", runID),
	}
	for _, rel := range relDirs {
		if err = root.MkdirAll(rel, 0o700); err != nil {
			err = fmt.Errorf("creating run directory: %w", err)
			break
		}
	}
	return paths, errors.Join(err, root.Close())
}

// WriteMaterialFiles writes every entry in files into materialDir with mode
// 0600 through os.OpenRoot, refusing symlinks and non-regular targets.
func WriteMaterialFiles(materialDir string, files map[string][]byte) error {
	root, err := os.OpenRoot(materialDir)
	if err != nil {
		return fmt.Errorf("opening material directory: %w", err)
	}
	for name, data := range files {
		if err = writeOpenedRootFile(root, name, data, 0o600); err != nil {
			err = fmt.Errorf("writing %s: %w", name, err)
			break
		}
	}
	return errors.Join(err, root.Close())
}

// CleanRunDir safely removes a verified run-owned cache directory under
// RunsRoot(home) without following symlinks and without touching LogsRoot.
func CleanRunDir(home, runDir string) error {
	cacheBase := filepath.Clean(RunsRoot(home))
	cleanDir := filepath.Clean(runDir)
	if !filepath.IsAbs(home) || filepath.Dir(cleanDir) != cacheBase ||
		!validSegment(filepath.Base(cleanDir)) {
		return fmt.Errorf("refusing cleanup outside run cache root: %q", runDir)
	}
	baseRoot, err := os.OpenRoot(cacheBase)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	name := filepath.Base(cleanDir)
	info, statErr := baseRoot.Lstat(name)
	if errors.Is(statErr, fs.ErrNotExist) {
		return baseRoot.Close()
	}
	if statErr != nil || !info.IsDir() {
		return errors.Join(
			fmt.Errorf("run cache entry %q is not a real directory", name),
			baseRoot.Close(),
		)
	}
	scratchErr := sandbox.RemoveScratch(filepath.Join(cleanDir, "tmp"))
	rmErr := baseRoot.RemoveAll(name)
	return errors.Join(scratchErr, rmErr, baseRoot.Close())
}

// ListRunDirs returns the names of real run directories inside RunsRoot(home).
func ListRunDirs(home string) ([]string, error) {
	root, err := os.OpenRoot(RunsRoot(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, readErr := fs.ReadDir(root.FS(), ".")
	var names []string
	for _, e := range entries {
		if e.Type().IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, errors.Join(readErr, root.Close())
}

func copyExecutable(srcPath, runDir string) error {
	if strings.TrimSpace(srcPath) == "" || !filepath.IsAbs(srcPath) {
		return errors.New("zk executable path must be an absolute path")
	}
	realSrc, err := filepath.EvalSymlinks(srcPath)
	if err != nil {
		return fmt.Errorf("resolving zk executable: %w", err)
	}
	srcRoot, err := os.OpenRoot(filepath.Dir(realSrc))
	var in *os.File
	if err == nil {
		in, err = srcRoot.Open(filepath.Base(realSrc))
	}
	if err != nil {
		if srcRoot != nil {
			err = errors.Join(err, srcRoot.Close())
		}
		return fmt.Errorf("opening zk executable: %w", err)
	}
	err = writeStreamToRoot(runDir, "zk", in, 0o700)
	return errors.Join(err, in.Close(), srcRoot.Close())
}

func writeStreamToRoot(
	dir, name string, src io.Reader, perm fs.FileMode,
) error {
	dstRoot, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	out, openErr := dstRoot.OpenFile(
		name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm,
	)
	if openErr != nil {
		return errors.Join(openErr, dstRoot.Close())
	}
	_, cpErr := io.Copy(out, src)
	return errors.Join(cpErr, out.Chmod(perm), out.Close(), dstRoot.Close())
}

func writeRootFile(dir, name string, data []byte, perm fs.FileMode) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	err = writeOpenedRootFile(root, name, data, perm)
	return errors.Join(err, root.Close())
}

func writeOpenedRootFile(
	root *os.Root, name string, data []byte, perm fs.FileMode,
) error {
	if fi, err := root.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		return errors.New("target is not a regular file")
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, wErr := f.Write(data)
	return errors.Join(wErr, f.Chmod(perm), f.Close())
}

func writeControlFiles(
	vendor ai.Vendor, paths Paths, policy GatePolicy, schema, agentsMD []byte,
) error {
	gateBytes, gateErr := json.MarshalIndent(policy, "", "  ")
	hookScript, hookErr := vendor.RenderHook(ai.HookConfig{
		ZKPath: paths.ZKPath, PolicyPath: paths.GatePath,
	})
	hooksJSON, settingsJSON, cfgErr := vendor.RenderHooksConfig(paths.HookPath)
	if err := errors.Join(gateErr, hookErr, cfgErr); err != nil {
		return err
	}
	writes := []struct {
		dir, name string
		data      []byte
		perm      fs.FileMode
	}{
		{paths.RunDir, "form.json", schema, 0o600},
		{paths.RunDir, "gate.json", gateBytes, 0o600},
		{paths.RunDir, "hook.sh", hookScript, 0o700},
		{paths.RunDir, "settings.json", settingsJSON, 0o600},
		{
			filepath.Join(paths.WorkspaceDir, ".agents"),
			"hooks.json", hooksJSON, 0o600,
		},
	}
	if len(agentsMD) > 0 {
		writes = append(writes, struct {
			dir, name string
			data      []byte
			perm      fs.FileMode
		}{paths.WorkspaceDir, "AGENTS.md", agentsMD, 0o600})
	}
	for _, w := range writes {
		if err := writeRootFile(w.dir, w.name, w.data, w.perm); err != nil {
			return fmt.Errorf("writing %s: %w", w.name, err)
		}
	}
	return nil
}
