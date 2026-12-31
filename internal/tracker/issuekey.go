package tracker

import (
	"errors"
	"strings"
)

// ErrIssueKey reports a blank issue key or one containing whitespace.
var ErrIssueKey = errors.New("invalid issue key")

// IssueKey is a validated, immutable issue identifier matched without regard
// to letter case.
type IssueKey struct {
	raw string
}

// ParseIssueKey validates raw as a non-blank issue identifier containing no
// whitespace. The returned error never echoes raw input.
func ParseIssueKey(raw string) (IssueKey, error) {
	if strings.TrimSpace(raw) == "" || strings.ContainsAny(raw, " \t\r\n") {
		return IssueKey{}, ErrIssueKey
	}
	return IssueKey{raw: raw}, nil
}

// Key returns the uppercased lookup key for case-insensitive matching.
func (k IssueKey) Key() string {
	return strings.ToUpper(k.raw)
}

// Equal reports whether k and other match without regard to letter case.
func (k IssueKey) Equal(other IssueKey) bool {
	return k.Key() == other.Key()
}
