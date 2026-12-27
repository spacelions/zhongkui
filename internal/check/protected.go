// Package check holds zk's hard checks. A check judges only the data it is
// handed: it reads no files and runs no programs.
package check

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spacelions/zhongkui/internal/config"
)

// Protected is the protected-files check. It returns the paths in changed
// that touch what a pattern in either of the protected lists covers, as they
// were given and in the order given. In a pattern, `*` matches any run of
// characters within one segment, never a `/`, and every other character
// matches itself. A segment that is exactly `**` matches zero or more
// directories, so `docs/**/a.md` matches docs/a.md and docs/x/y/a.md. Last in
// a pattern, it covers everything below the directory before it.
//
// Names are compared the way a Mac compares them: `A` to `Z` count as `a` to
// `z`, and the 11 letters in macLetters as the plain letters they stand for.
//
// Since a checkout on a Mac can replace a file with a folder, or a folder
// with a file, two more kinds of path are returned:
//   - a path under one that a pattern matches: agents.md/x for `AGENTS.md`.
//   - a directory that a pattern goes through before its last segment and
//     its first `**`: docs and DOCS/RULES for `docs/rules/**`.
func Protected(lists config.Protected, changed []string) []string {
	return MatchingPaths(slices.Concat(lists.Documents, lists.Files), changed)
}

// MatchesPath reports whether changing path touches what pattern covers,
// using the same path-matching and Mac name-folding rules as Protected.
func MatchesPath(pattern, path string) bool {
	return touches(
		strings.Split(fold(pattern), "/"),
		strings.Split(fold(path), "/"),
	)
}

// MatchingPaths returns the paths in changed that touch what any pattern in
// patterns covers, as they were given and in the order given.
func MatchingPaths(patterns, changed []string) []string {
	folded := make([]string, len(patterns))
	for i, pattern := range patterns {
		folded[i] = fold(pattern)
	}
	var touched []string
	for _, name := range changed {
		segments := strings.Split(fold(name), "/")
		if slices.ContainsFunc(folded, func(pattern string) bool {
			return touches(strings.Split(pattern, "/"), segments)
		}) {
			touched = append(touched, name)
		}
	}
	return touched
}

// touches reports whether a change to the path name can change what pattern
// covers.
func touches(pattern, name []string) bool {
	// The path is one that the pattern matches, or lies under one.
	for i := range name {
		if match(pattern, name[:i+1]) {
			return true
		}
	}
	// The path is a directory that the pattern goes through.
	dirs := pattern[:len(pattern)-1]
	if i := slices.Index(dirs, "**"); i >= 0 {
		dirs = dirs[:i]
	}
	return len(name) <= len(dirs) && match(dirs[:len(name)], name)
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

// match reports whether the segments of a path match those of a pattern.
func match(pattern, name []string) bool {
	for len(pattern) > 0 && pattern[0] != "**" {
		if len(name) == 0 || !matchSegment(pattern[0], name[0]) {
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

// matchSegment reports whether name matches pattern, both one segment. In
// the pattern, `*` matches any run of characters, and every other character
// matches itself, so no pattern is malformed.
func matchSegment(pattern, name string) bool {
	first, rest, star := strings.Cut(pattern, "*")
	if !star {
		return name == pattern
	}
	name, ok := strings.CutPrefix(name, first)
	if !ok {
		return false
	}
	// Each part between two stars comes next in name, as early as it can,
	// and the part after the last star ends what is left.
	parts := strings.Split(rest, "*")
	last := len(parts) - 1
	for _, part := range parts[:last] {
		_, after, found := strings.Cut(name, part)
		if !found {
			return false
		}
		name = after
	}
	return strings.HasSuffix(name, parts[last])
}
