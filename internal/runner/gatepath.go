// gatepath.go checks file paths and task names for the gate on disk. Every
// read or write path must be a clean absolute path, and reads are opened
// through os.Root inside the run's checkout, review material, or own output
// folder so symlinks cannot escape into other files on the machine.

package runner

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/check"
)

func resolveReadTarget(
	policy GatePolicy, req agy.HookRequest, tool *check.ToolRequest,
) {
	if !filepath.IsAbs(req.Path) || filepath.Clean(req.Path) != req.Path {
		tool.ReadDeniedReason = "read path must be a clean absolute path"
		return
	}
	roots := []struct {
		kind check.RootKind
		dir  string
	}{
		{check.RootCheckout, policy.CheckoutDir},
		{check.RootMaterial, policy.MaterialDir},
		{check.RootOwnOutput, policy.OutputDir},
	}
	var lastReason string
	for _, r := range roots {
		if r.dir == "" {
			continue
		}
		rel, matched, ok, reason := probeDir(r.dir, req.Path)
		if ok {
			tool.ReadRoot, tool.ReadPath, tool.ReadRegular = r.kind, rel, true
			return
		}
		if matched {
			lastReason = reason
		}
	}
	if policy.ConvOutRoot != "" {
		rel, matched, ok, reason := probeConvOutput(policy, req)
		if ok {
			tool.ReadRoot = check.RootOwnOutput
			tool.ReadPath, tool.ReadRegular = rel, true
			return
		}
		if matched {
			lastReason = reason
		}
	}
	if lastReason == "" {
		lastReason = "read target is outside the permitted roots"
	}
	tool.ReadDeniedReason = lastReason
}

func probeConvOutput(
	policy GatePolicy, req agy.HookRequest,
) (string, bool, bool, string) {
	realBase, err := filepath.EvalSymlinks(policy.ConvOutRoot)
	if err != nil || !validSegment(req.ConversationID) {
		return "", false, false, ""
	}
	rawDir := filepath.Join(policy.ConvOutRoot, req.ConversationID)
	realDir := filepath.Join(realBase, req.ConversationID)
	if !sameDirPath(req.ArtifactDirectoryPath, rawDir, realDir) {
		return "", false, false, ""
	}
	baseRoot, err := os.OpenRoot(realBase)
	if err != nil {
		return "", false, false, ""
	}
	convRoot, err := baseRoot.OpenRoot(req.ConversationID)
	if errors.Join(err, baseRoot.Close()) != nil {
		return "", false, false, ""
	}
	return probeOpenedRoot(convRoot, rawDir, realDir, req.Path)
}

func probeDir(rootDir, target string) (string, bool, bool, string) {
	realDir, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return "", false, false, ""
	}
	root, err := os.OpenRoot(realDir)
	if err != nil {
		return "", false, false, ""
	}
	return probeOpenedRoot(root, rootDir, realDir, target)
}

func probeOpenedRoot(
	root *os.Root, rawDir, realDir, target string,
) (string, bool, bool, string) {
	rel, matched, ok, reason := inspectRootFile(root, rawDir, realDir, target)
	closed := root.Close() == nil
	return rel, matched, ok && closed, reason
}

func inspectRootFile(
	root *os.Root, rawDir, realDir, target string,
) (string, bool, bool, string) {
	rel, matched := stripPrefix(rawDir, target)
	if !matched {
		rel, matched = stripPrefix(realDir, target)
	}
	if !matched {
		return "", false, false, ""
	}
	fi, err := root.Stat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", true, false, "read target does not exist"
		}
		return "", true, false, "read target escapes permitted root"
	}
	if !fi.Mode().IsRegular() {
		return "", true, false, "read target is not a regular file"
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", true, false, "read target could not be opened"
	}
	fi2, err := f.Stat()
	err = errors.Join(err, f.Close())
	regular := err == nil && fi2.Mode().IsRegular() && os.SameFile(fi, fi2)
	return rel, true, regular, ""
}

func resolveHandInTarget(resultFile, target string) (bool, string) {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return false, "write path must be a clean absolute path"
	}
	base := filepath.Base(target)
	if base != filepath.Base(resultFile) {
		return false, "writes are only allowed to the pinned result file"
	}
	wantDir, err := filepath.EvalSymlinks(filepath.Dir(resultFile))
	if err != nil {
		return false, "hand-in directory is unavailable"
	}
	gotDir, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil || gotDir != wantDir {
		return false, "writes are only allowed to the pinned result file"
	}
	return checkHandInFile(wantDir, base)
}

func checkHandInFile(dir, name string) (bool, string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, "hand-in directory is unavailable"
	}
	fi, err := root.Lstat(name)
	err = errors.Join(err, root.Close())
	if err == nil && !fi.Mode().IsRegular() {
		return false, "hand-in target must be a regular file"
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, "hand-in target cannot be inspected"
	}
	return true, ""
}

func stripPrefix(base, target string) (string, bool) {
	clean := filepath.Clean(base)
	if target == clean {
		return ".", true
	}
	return strings.CutPrefix(target, clean+string(filepath.Separator))
}

func sameDirPath(got, rawWant, realWant string) bool {
	if got == "" {
		return false
	}
	clean := filepath.Clean(got)
	return clean == filepath.Clean(rawWant) || clean == filepath.Clean(realWant)
}

func validSegment(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
			(r < '0' || r > '9') && r != '-' && r != '_'
	})
}

func readRootFileOptional(
	dir, name string, limit int64,
) (data []byte, ok bool, err error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	data, ok, err = readOpenedOptional(root, name, limit)
	return data, ok, errors.Join(err, root.Close())
}

func readOpenedOptional(
	root *os.Root, name string, limit int64,
) ([]byte, bool, error) {
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !fi.Mode().IsRegular() {
		return nil, true, errors.New("file is not a regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, true, err
	}
	data, rErr := io.ReadAll(io.LimitReader(f, limit))
	return data, true, errors.Join(rErr, f.Close())
}
