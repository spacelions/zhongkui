package sharedkernel

import (
	"errors"
	"fmt"
)

const (
	sha1HexLen   = 40
	sha256HexLen = 64
)

// ErrCommitSHA reports that a string is not a full lowercase Git commit hash.
var ErrCommitSHA = errors.New("invalid commit SHA")

// CommitSHA is a validated, immutable, full lowercase hexadecimal Git commit
// hash (SHA-1 or SHA-256).
type CommitSHA struct {
	hex string
}

// ParseCommitSHA validates raw as a 40- or 64-character lowercase hexadecimal
// Git commit hash. Errors never echo raw input.
func ParseCommitSHA(raw string) (CommitSHA, error) {
	if len(raw) != sha1HexLen && len(raw) != sha256HexLen {
		return CommitSHA{}, fmt.Errorf("%w: must be 40 or 64 lowercase hex characters", ErrCommitSHA)
	}
	for i := range len(raw) {
		if !isLowerHex(raw[i]) {
			return CommitSHA{}, fmt.Errorf("%w: must contain only lowercase hex characters", ErrCommitSHA)
		}
	}
	return CommitSHA{hex: raw}, nil
}

// String returns the validated lowercase hexadecimal commit hash.
func (c CommitSHA) String() string {
	return c.hex
}

func isLowerHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')
}
