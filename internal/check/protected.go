// Package check holds zk's hard checks. A check judges only the data it is
// handed: it reads no files and runs no programs.
//
// Protected is the protected-files check. A protected pattern is a path
// whose segments may use path.Match's wildcards, so `*` never crosses a
// `/`. A segment that is exactly `**` matches any number of whole segments,
// none included: `docs/rules/**` covers everything under docs/rules, and
// `docs/**/a.md` matches docs/a.md and docs/x/y/a.md.
package check

import (
	"path"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/config"
)

// Protected returns the paths in changed that a pattern in either of the
// protected lists matches, in the order given.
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

// match reports whether the segments of a path match those of a pattern.
func match(pattern, name []string) bool {
	for len(pattern) > 0 && pattern[0] != "**" {
		if len(name) == 0 {
			return false
		}
		// path.Match fails only on a malformed pattern, which matches
		// nothing.
		if ok, _ := path.Match(pattern[0], name[0]); !ok {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	if len(pattern) == 0 {
		return len(name) == 0
	}
	// pattern[0] is `**`: let it take none of the segments, then one, two...
	for i := range len(name) + 1 {
		if match(pattern[1:], name[i:]) {
			return true
		}
	}
	return false
}
