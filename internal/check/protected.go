// Package check holds zk's hard checks. A check judges only the data it is
// handed: it reads no files and runs no programs.
package check

import (
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spacelions/zhongkui/internal/config"
)

// Protected is the protected-files check. It returns the paths in changed
// that a pattern in either of the protected lists matches, in the order
// given. In a pattern, `*` matches any run of characters within one
// segment, never a `/`, and every other character matches itself. A segment
// that is exactly `**` matches zero or more directories, so `docs/**/a.md`
// matches docs/a.md and docs/x/y/a.md. Last in a pattern, it covers
// everything below the directory before it: `docs/rules/**` matches
// docs/rules/a/b.md, but not a file named docs/rules.
func Protected(lists config.Protected, changed []string) []string {
	patterns := slices.Concat(lists.Documents, lists.Files)
	for i, pattern := range patterns {
		patterns[i] = fold(pattern)
	}
	var touched []string
	for _, name := range changed {
		segments := strings.Split(fold(name), "/")
		if slices.ContainsFunc(patterns, func(pattern string) bool {
			return match(strings.Split(pattern, "/"), segments)
		}) {
			touched = append(touched, name)
		}
	}
	return touched
}

// macLetters spells out the letters, other than `A` to `Z`, that a Mac reads
// as plain ones in file names.
var macLetters = map[rune]string{
	'\u00df': "ss",  // sharp s
	'\u017f': "s",   // long s
	'\u1e9e': "ss",  // capital sharp s
	'\u212a': "k",   // Kelvin sign
	'\ufb00': "ff",  // ligature ff
	'\ufb01': "fi",  // ligature fi
	'\ufb02': "fl",  // ligature fl
	'\ufb03': "ffi", // ligature ffi
	'\ufb04': "ffl", // ligature ffl
	'\ufb05': "st",  // ligature long s t
	'\ufb06': "st",  // ligature st
}

// fold rewrites a path or a pattern so that names a Mac takes for the same
// file come out equal. Everything else stays as it is, down to bytes that are
// not UTF-8.
func fold(s string) string {
	var folded strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		switch plain, ok := macLetters[r]; {
		case ok:
			folded.WriteString(plain)
		case 'A' <= r && r <= 'Z':
			folded.WriteRune(r - 'A' + 'a')
		default:
			folded.WriteString(s[:size])
		}
		s = s[size:]
	}
	return folded.String()
}

// literal escapes the characters other than `*` that path.Match treats as
// special, so they match themselves.
var literal = strings.NewReplacer(`\`, `\\`, `?`, `\?`, `[`, `\[`)

// match reports whether the segments of a path match those of a pattern.
func match(pattern, name []string) bool {
	for len(pattern) > 0 && pattern[0] != "**" {
		if len(name) == 0 {
			return false
		}
		// Escaped, a pattern cannot be malformed, so path.Match cannot fail.
		if ok, _ := path.Match(literal.Replace(pattern[0]), name[0]); !ok {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	if len(pattern) == 0 {
		return len(name) == 0
	}
	// pattern[0] is `**`. Last in the pattern, it needs a segment to cover.
	if len(pattern) == 1 {
		return len(name) > 0
	}
	// Elsewhere, let it take none of the segments, then one, two...
	for i := range len(name) + 1 {
		if match(pattern[1:], name[i:]) {
			return true
		}
	}
	return false
}
