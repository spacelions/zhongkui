package forge

import "github.com/spacelions/zhongkui/internal/forge/internal/repository"

// RepositoryOf returns the repository, as owner/name, that a remote's address
// on the service points to. The address is not repeated in the error, since
// it can hold a password.
func RepositoryOf(address string) (string, error) {
	return repository.Of(address)
}
