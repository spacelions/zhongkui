// Package github adapts GitHub's REST and GraphQL APIs and local SQLite
// tables to zk's forge types in internal/forge. Behind it,
// internal/forge/github/internal/ speaks only GitHub's words: client calls
// the API, response holds its structs, pullrequest interprets pull requests,
// mainbranch summarizes main branches, changes computes poll diffs, repository
// handles github.com remote addresses and owner/name validation, and storage
// owns GitHub's tables. Only cmd/zk wires this adapter.
package github

import (
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/repository"
)

// Service is what people call the service behind this adapter.
const Service = client.Service

// RemoteParser extracts GitHub owner/name values from git remote addresses.
type RemoteParser struct{}

// RepositoryOf returns the repository, as owner/name, that a remote's address
// on GitHub points to. The address is not repeated in the error, since it can
// hold a password.
func (RemoteParser) RepositoryOf(address string) (string, error) {
	return repository.Of(address)
}
