// Package linear adapts Linear's GraphQL API to zk's tracker domain. It
// holds Linear's request client, wire-format structs, display name, and API
// key callback; only cmd/zk/main.go wires this package into callers.
//
// No piece reads the keychain or the environment. Users, zk auth's piece, is
// handed the key that it checks; Poll and Projects get the key each time they
// ask, with the Key that cmd/zk made them with. The key goes into the
// Authorization header and nowhere else.
package linear

import (
	"context"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
)

// Service is what people call Linear in text that reports what it handed over.
const Service = client.Service

// Key is how a piece gets Linear's API key when a question needs it.
type Key func(context.Context) (string, error)
