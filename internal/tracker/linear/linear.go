// Package linear adapts Linear's GraphQL API and stored issue rows to zk's
// vendor-neutral internal/tracker types. Behind it,
// internal/tracker/linear/internal/ speaks only Linear's words: client calls
// the API and decodes responses; response holds Linear's structs; issue holds
// zk's readings of a Linear issue; changes says what changed since the last
// poll; and storage keeps rows through internal/store. It only reads Linear,
// refuses redirects, and is wired only in cmd/zk.
//
// No piece reads the keychain or the environment. UserQuery is handed the key
// it checks; PollCommand and ProjectsQuery call their Key callback each time
// they ask. The key goes into the Authorization header and nowhere else.
package linear

import (
	"context"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
)

// Service is what people call Linear in text that reports what it handed over.
const Service = client.Service

// Key is how a piece gets the Linear API key when a question needs it: cmd/zk
// hands each piece the one that its user gets the key with.
type Key func(context.Context) (string, error)
