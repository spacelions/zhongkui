// Package linear adapts Linear's GraphQL API to zk's tracker domain. It
// holds Linear's request client, wire-format structs, response translation,
// display name, and API key callback; only cmd/zk/main.go wires this package
// into callers.
//
// No piece reads the keychain or the environment. Users, zk auth's piece, is
// handed the key that it checks; Poll and Projects get the key each time they
// ask, with the Key that cmd/zk made them with. The key goes into the
// Authorization header and nowhere else.
package linear

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/httpapi"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
)

// Name is what people call Linear in text that reports what it handed over.
const Name = client.Service

// ChangeService is Linear's fixed tag in zk's records of what changed. Unlike
// Name, which people read, it is stored, so it must stay the same.
const ChangeService = "linear"

// Key is how a piece gets Linear's API key when a question needs it.
type Key func(context.Context) (string, error)

// failed tells why Linear gave no response in zk's words.
func failed(why error) *tracker.Failure {
	until, backOff := httpapi.Wait(why)
	return &tracker.Failure{
		Reason: why.Error(), Until: until, BackOff: backOff,
		Redirected: errors.Is(why, httpapi.ErrRedirect),
	}
}
