// Package polling is zk's one place for polling outside services. It owns
// the record of each poll, when to poll again, how long to wait after a poll
// that got no response, and from when the changes of each followed thing
// count. It polls Linear and GitHub through their front doors'
// PollCommands, and knows nothing of their issues or pull requests.
//
// Behind it, internal/polling/internal/ holds two rooms: schedule decides
// when to poll and how long to wait, and storage keeps the record of each
// poll. Only storage uses the store; schedule gets a function to read the
// record and one to keep it. In front of it, zk sees only the pieces, each
// in a command_ or query_ file, and the types of this file. Only the
// pieces' constructors take the store, which they hand to storage; cmd/zk
// hands each piece only to the part that needs it.
package polling
