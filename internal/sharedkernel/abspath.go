package sharedkernel

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// ErrAbsPath reports that a string is not a safe non-root absolute path.
var ErrAbsPath = errors.New("invalid absolute path")

// AbsPath is a validated, immutable, non-root POSIX absolute path without
// control characters that could split shell lines or arguments.
type AbsPath struct {
	raw string
}

// ParseAbsPath validates raw as a non-root absolute path that does not clean
// to "/" and contains no NUL, CR, or LF characters. Errors never echo raw
// input.
func ParseAbsPath(raw string) (AbsPath, error) {
	if len(raw) < 2 || raw[0] != '/' {
		return AbsPath{}, fmt.Errorf("%w: must be a non-root absolute path", ErrAbsPath)
	}
	if strings.ContainsAny(raw, "\x00\r\n") {
		return AbsPath{}, fmt.Errorf("%w: must not contain control characters", ErrAbsPath)
	}
	if path.Clean(raw) == "/" {
		return AbsPath{}, fmt.Errorf("%w: must not resolve to root", ErrAbsPath)
	}
	return AbsPath{raw: raw}, nil
}

// String returns the validated path as originally supplied.
func (p AbsPath) String() string {
	return p.raw
}

// IsClean reports whether p is already in its shortest lexical form.
func (p AbsPath) IsClean() bool {
	return path.Clean(p.raw) == p.raw
}
