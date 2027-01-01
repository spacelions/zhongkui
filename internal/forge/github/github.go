// Package github implements zk's GitHub adapter for internal/forge. It
// speaks GitHub's REST and GraphQL APIs through internal/httpapi and keeps
// GitHub's own wire shapes, owner/name rules, and token handling private.
package github

import (
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/repository"
)

// Service is what people call GitHub in user-facing messages.
const Service = client.Service

// Key identifies GitHub in persisted cross-service change rows.
const Key = "github"

// Remotes parses GitHub remote addresses into owner/name strings.
type Remotes struct{}

// RepositoryOf returns the owner/name repository that address points to.
// The address is not repeated in the error, since it can hold a password.
func (Remotes) RepositoryOf(address string) (string, error) {
	return repository.Of(address)
}
