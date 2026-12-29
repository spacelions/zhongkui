// Package repository knows which names are a repository's owner/name, and
// which owner/name a remote's address points to.
package repository

import (
	"errors"
	"regexp"
)

// pattern matches owner/name. Neither part may be empty or made of dots only,
// since that would change the path of a request: each needs a character other
// than a dot.
var pattern = regexp.MustCompile(`^\.*[\w-][\w.-]*/\.*[\w-][\w.-]*$`)

// addressOfRepository matches the address of a repository on github.com, as
// git takes it for a remote: an http, https, ssh or git URL, or the short form
// of ssh, such as git@github.com:owner/name.git. It captures owner/name.
var addressOfRepository = regexp.MustCompile(
	`(?i)^(?:(?:https?|ssh|git)://(?:[^/@]*@)?github\.com(?::\d+)?/|` +
		`(?:[^/@:]+@)?github\.com:/?)([^/]+/[^/]+?)(?:\.git)?/?$`,
)

// Valid reports whether name is owner/name.
func Valid(name string) bool {
	return pattern.MatchString(name)
}

// Of returns the repository, as owner/name, that a remote's address points
// to. The address is not repeated in the error, since it can hold a password.
func Of(address string) (string, error) {
	found := addressOfRepository.FindStringSubmatch(address)
	if found == nil || !Valid(found[1]) {
		return "", errors.New(
			"the remote origin is not a repository on github.com",
		)
	}
	return found[1], nil
}
