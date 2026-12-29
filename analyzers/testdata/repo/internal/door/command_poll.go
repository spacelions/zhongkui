package door

import "example.com/repo/internal/store"

// PollCommand is the piece that command_poll.go may declare.
type PollCommand struct{ store store.Store }

// NewPollCommand takes the store, as a constructor may: not a leak.
func NewPollCommand(s store.Store) PollCommand { return PollCommand{store: s} }

// Store lets the store out through a piece's method.
func (c PollCommand) Store() store.Store { return c.store }

// Extra is a shape outside types.go.
type Extra struct{}

// pollCommand is spelled as the piece, but unexported.
type pollCommand struct{}

// Pollcommand is the piece with its suffix in the wrong case.
type Pollcommand struct{}
