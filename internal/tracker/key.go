package tracker

import (
	"errors"
	"strings"
)

// ErrIssueKey reports that a string is not a valid issue key.
var ErrIssueKey = errors.New("invalid issue key")

// IssueKey is a validated, immutable tracker issue identifier that compares
// case-insensitively without assuming a specific tracker's key syntax.
type IssueKey struct {
	raw string
}

// ParseIssueKey validates raw as a non-empty issue identifier without
// whitespace. Errors never echo raw input.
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

// Equal reports whether k and other refer to the same issue key regardless of
// letter case.
func (k IssueKey) Equal(other IssueKey) bool {
	return k.Key() == other.Key()
}
