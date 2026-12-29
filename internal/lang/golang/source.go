// Which files are Go source.

package golang

import "strings"

// IsSource reports whether path names a Go source file: one whose name ends
// in .go, in exactly that case.
func IsSource(path string) bool {
	return strings.HasSuffix(path, ".go")
}
