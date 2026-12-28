package github

import "github.com/spacelions/zhongkui/internal/github/internal/client"

// RepositoryOf returns the repository, as owner/name, that a remote's address
// on github.com points to. The address is not repeated in the error, since it
// can hold a password.
func RepositoryOf(address string) (string, error) {
	return client.RepositoryOf(address)
}
