// Package sharedkernel defines immutable, standard-library-only value objects
// shared across independent packages without coupling their domains.
package sharedkernel

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrRepository reports that a string is not a valid multi-segment repository name.
var ErrRepository = errors.New("invalid repository")

// repoSegmentPattern matches a single safe path segment. Leading dots are
// allowed for names such as ".config", while empty and dot-only segments are
// rejected because each segment requires at least one non-dot character.
var repoSegmentPattern = regexp.MustCompile(`^\.*[\w-][\w.-]*$`)

// Repository is a validated, immutable, slash-separated repository name with
// at least two safe segments.
type Repository struct {
	raw string
}

// ParseRepository validates raw as a slash-separated repository name with at
// least two safe segments. Errors never echo raw input.
func ParseRepository(raw string) (Repository, error) {
	parts := strings.Split(raw, "/")
	if len(parts) < 2 {
		return Repository{}, fmt.Errorf("%w: must contain at least two segments", ErrRepository)
	}
	for _, seg := range parts {
		if !repoSegmentPattern.MatchString(seg) {
			return Repository{}, fmt.Errorf("%w: invalid segment", ErrRepository)
		}
	}
	return Repository{raw: raw}, nil
}

// String returns the validated repository name in its original letter case.
func (r Repository) String() string {
	return r.raw
}

// Key returns the lowercased lookup key for case-insensitive matching.
func (r Repository) Key() string {
	return strings.ToLower(r.raw)
}

// IsZero reports whether r is the zero Repository, which names no repository.
func (r Repository) IsZero() bool {
	return r.raw == ""
}

// Segments returns a fresh slice containing each slash-separated segment of r,
// or nil for the zero value.
func (r Repository) Segments() []string {
	if r.IsZero() {
		return nil
	}
	return strings.Split(r.raw, "/")
}

// Equal reports whether r and other match case-insensitively.
func (r Repository) Equal(other Repository) bool {
	return r.Key() == other.Key()
}

// Compare orders r and other case-insensitively, breaking ties by original
// letter case so ordering is deterministic.
func (r Repository) Compare(other Repository) int {
	if c := cmp.Compare(r.Key(), other.Key()); c != 0 {
		return c
	}
	return cmp.Compare(r.raw, other.raw)
}
