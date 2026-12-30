// session.go holds Antigravity's own per-session folder layout and task
// ownership naming, so the runner and permission check never see .gemini,
// brain, or <conversation>/<task>.

package agy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
)

func ownOutputDirs(home, sessionID, reportedDir string) []string {
	if home == "" || !validSegment(sessionID) || reportedDir == "" {
		return nil
	}
	base := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil
	}
	rawDir := filepath.Join(base, sessionID)
	realDir := filepath.Join(realBase, sessionID)
	if !sameDirPath(reportedDir, rawDir, realDir) {
		return nil
	}
	if !isRealSessionDir(realBase, sessionID) {
		return nil
	}
	return []string{rawDir}
}

func isRealSessionDir(realBase, sessionID string) bool {
	root, err := os.OpenRoot(realBase)
	if err != nil {
		return false
	}
	fi, statErr := root.Lstat(sessionID)
	closeErr := root.Close()
	return statErr == nil && closeErr == nil && fi.IsDir()
}

func ownTask(sessionID string, action ai.TaskAction, taskID string) bool {
	if sessionID == "" {
		return false
	}
	if action == ai.TaskList {
		return true
	}
	if prefix, rest, hasSlash := strings.Cut(taskID, "/"); hasSlash {
		return prefix == sessionID && validSegment(rest)
	}
	return validSegment(taskID)
}

func sameDirPath(got, rawWant, realWant string) bool {
	clean := filepath.Clean(got)
	return clean == filepath.Clean(rawWant) || clean == filepath.Clean(realWant)
}

func validSegment(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
			(r < '0' || r > '9') && r != '-' && r != '_'
	})
}
