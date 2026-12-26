package github

import (
	"errors"
	"regexp"
)

// addressOfRepository matches the address of a repository on github.com, as
// git takes it for a remote: an http, https, ssh or git URL, or the short form
// of ssh, such as git@github.com:owner/name.git. It captures owner/name.
var addressOfRepository = regexp.MustCompile(
	`(?i)^(?:(?:https?|ssh|git)://(?:[^/@]*@)?github\.com(?::\d+)?/|` +
		`(?:[^/@:]+@)?github\.com:/?)([^/]+/[^/]+?)(?:\.git)?/?$`,
)

// RepositoryOf returns the repository, as owner/name, that a remote's address
// points to. The address is not repeated in the error, since it can hold a
// password.
func RepositoryOf(address string) (string, error) {
	found := addressOfRepository.FindStringSubmatch(address)
	if found == nil || !repositoryPattern.MatchString(found[1]) {
		return "", errors.New(
			"the remote origin is not a repository on github.com",
		)
	}
	return found[1], nil
}
