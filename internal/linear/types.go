package linear

import "context"

// Key is how a piece gets Linear's key when a question to Linear needs it:
// cmd/zk hands each piece the one that its user gets the key with.
type Key func(context.Context) (string, error)
