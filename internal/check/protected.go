// Package check holds zk's hard checks. A check judges only the data it is
// handed: it reads no files and runs no programs.
//
// Protected and Commands judge what zk verify gathered. Hard judges the
// results that CI's parallel jobs handed in, as internal/report read them
// back, against the commands that the base branch's settings declare,
// which internal/config gives part by part: a declared part with no
// result, a declared command that did not run, and a result that cannot
// be read all fail, so nothing that went missing passes. It returns
// internal/report's HardChecks, which internal/report writes up.
package check

import (
	"path"
	"slices"
	"strings"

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
	var touched []string
	for _, name := range changed {
		segments := strings.Split(name, "/")
		if slices.ContainsFunc(patterns, func(pattern string) bool {
			return match(strings.Split(pattern, "/"), segments)
		}) {
			touched = append(touched, name)
		}
	}
	return touched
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
