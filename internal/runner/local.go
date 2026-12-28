// Machine-local settings reader and optional private file helpers for AI runs:
// reads the optional user config.toml under ~/Library/Application Support/zk
// through os.OpenRoot, returning defaults when absent and surfacing errors.

package runner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spacelions/zhongkui/internal/config"
)

const maxLocalConfigBytes = 64 << 10

// LocalConfigPath returns the path to zk's optional machine-local config.toml.
func LocalConfigPath(home string) string {
	return filepath.Join(
		home, "Library", "Application Support", "zk", "config.toml",
	)
}

// ReadLocalConfig reads and parses zk's optional machine-local config.toml
// under home through os.OpenRoot. When the directory or file does not exist,
// it returns the defaults from config.ParseLocal(nil).
func ReadLocalConfig(home string) (config.LocalConfig, error) {
	if !filepath.IsAbs(home) {
		return config.LocalConfig{}, errors.New("home must be an absolute path")
	}
	dir := filepath.Dir(LocalConfigPath(home))
	data, ok, err := readRootFileOptional(
		dir, "config.toml", maxLocalConfigBytes+1,
	)
	if err != nil {
		return config.LocalConfig{}, fmt.Errorf(
			"reading local config.toml: %w", err,
		)
	}
	if !ok {
		return config.ParseLocal(nil)
	}
	if int64(len(data)) > maxLocalConfigBytes {
		return config.LocalConfig{}, errors.New("local config.toml exceeds 64 KiB")
	}
	return config.ParseLocal(data)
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
