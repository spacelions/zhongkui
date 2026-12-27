package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// validateRunID ensures id is a non-empty single-token identifier safe to embed
// in comments and diagnostic output.
func validateRunID(id string) error {
	if id == "" {
		return errors.New("run ID is empty")
	}
	for i := range len(id) {
		b := id[i]
		if b <= 0x20 || b == 0x7f || b == '/' || b == '\\' ||
			b == '\'' || b == '"' {
			return fmt.Errorf("run ID %q contains an unsafe character", id)
		}
	}
	return nil
}

// validatePath ensures path is a clean, non-root absolute path containing no
// control characters, quotes or backslashes that could alter shell or Seatbelt
// quoting.
func validatePath(name, path string) error {
	if path == "" || !filepath.IsAbs(path) ||
		filepath.Clean(path) != path || path == "/" {
		return fmt.Errorf("%s must be a clean absolute path: %q", name, path)
	}
	for i := range len(path) {
		b := path[i]
		if b < 0x20 || b == 0x7f || b == '\'' || b == '"' || b == '\\' {
			return fmt.Errorf("%s contains an unsafe character: %q", name, path)
		}
	}
	return nil
}

// resolvedDirs holds the canonicalized directory paths for a prepared run.
type resolvedDirs struct {
	runDir      string
	checkoutDir string
	scratchDir  string
	gitDir      string
}

// resolveDirs validates and canonicalizes RunDir, CheckoutDir, ScratchDir and
// optional GitDir and checks that their containment layout cannot expose
// control files or make read-only directories writable.
func resolveDirs(opts Options) (resolvedDirs, error) {
	var dirs resolvedDirs
	var err error
	dirs.runDir, err = resolveDir("run directory", opts.RunDir)
	if err != nil {
		return resolvedDirs{}, err
	}
	dirs.checkoutDir, err = resolveDir("checkout directory", opts.CheckoutDir)
	if err != nil {
		return resolvedDirs{}, err
	}
	dirs.scratchDir, err = resolveDir("scratch directory", opts.ScratchDir)
	if err != nil {
		return resolvedDirs{}, err
	}
	if opts.GitDir != "" {
		dirs.gitDir, err = resolveDir("git directory", opts.GitDir)
		if err != nil {
			return resolvedDirs{}, err
		}
	}
	if err := checkLayout(dirs); err != nil {
		return resolvedDirs{}, err
	}
	return dirs, nil
}

// resolveDir checks that path is a clean absolute path pointing to a real
// directory (not a symlink) and returns its canonical path.
func resolveDir(name, path string) (string, error) {
	if err := validatePath(name, path); err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", name, err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s must be a real directory: %q", name, path)
	}
	if err := validatePath(name, realPath); err != nil {
		return "", err
	}
	return realPath, nil
}

// checkLayout rejects directory layouts where control files could be read or
// written from inside the sandbox, or where read-only and writable areas
// overlap.
func checkLayout(dirs resolvedDirs) error {
	if within(dirs.runDir, dirs.scratchDir) {
		return errors.New("run directory must not sit inside scratch directory")
	}
	if within(dirs.runDir, dirs.checkoutDir) {
		return errors.New("run directory must not sit inside checkout directory")
	}
	if overlaps(dirs.checkoutDir, dirs.scratchDir) {
		return errors.New("checkout and scratch directories must not overlap")
	}
	if dirs.gitDir == "" {
		return nil
	}
	if overlaps(dirs.gitDir, dirs.runDir) {
		return errors.New("git and run directories must not overlap")
	}
	if overlaps(dirs.gitDir, dirs.scratchDir) {
		return errors.New("git and scratch directories must not overlap")
	}
	if overlaps(dirs.gitDir, dirs.checkoutDir) {
		return errors.New("git and checkout directories must not overlap")
	}
	return nil
}

// overlaps reports whether a and b are equal or one sits inside the other.
func overlaps(a, b string) bool {
	return within(a, b) || within(b, a)
}

// within reports whether child equals parent or sits inside parent.
func within(child, parent string) bool {
	return child == parent ||
		strings.HasPrefix(child, parent+string(filepath.Separator))
}

// resolveTools locates and validates sandbox-exec and nix, returning the
// canonical sandbox-exec path and nix's containing directory.
func resolveTools(opts Options) (sandboxExec, nixDir string, err error) {
	sandboxExec, err = resolveTool(opts.SandboxExec, "sandbox-exec")
	if err != nil {
		return "", "", err
	}
	nixBin, err := resolveTool(opts.Nix, "nix")
	if err != nil {
		return "", "", err
	}
	nixDir = filepath.Dir(nixBin)
	if nixDir == "/" || strings.ContainsRune(nixDir, os.PathListSeparator) {
		return "", "", fmt.Errorf("nix directory is unsafe for PATH: %q", nixDir)
	}
	return sandboxExec, nixDir, nil
}

// resolveTool validates an explicit tool path or locates name on PATH, then
// resolves symlinks and checks that the target is a regular executable file.
func resolveTool(given, name string) (string, error) {
	path := given
	if path == "" {
		found, err := exec.LookPath(name)
		if err != nil {
			return "", fmt.Errorf("locating %s: %w", name, err)
		}
		path = found
	}
	if err := validatePath(name, path); err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", name, err)
	}
	if err := validatePath(name, realPath); err != nil {
		return "", err
	}
	info, err := os.Stat(realPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%s is not an executable file: %q", name, path)
	}
	return realPath, nil
}

// splitAncestors collects the strict ancestor folders of targets, splitting
// those outside runDir from those at or inside runDir so Seatbelt can restore
// directory traversal without exposing control files.
func splitAncestors(runDir string, targets ...string) (outer, inRun []string) {
	outerSet := make(map[string]struct{})
	inRunSet := make(map[string]struct{})
	for _, target := range targets {
		for cur := filepath.Dir(target); cur != "/" && cur != "."; {
			if within(cur, runDir) {
				inRunSet[cur] = struct{}{}
			} else {
				outerSet[cur] = struct{}{}
			}
			cur = filepath.Dir(cur)
		}
	}
	outer = sortedKeys(outerSet)
	inRun = sortedKeys(inRunSet)
	return outer, inRun
}

// sortedKeys returns the sorted keys of set.
func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
