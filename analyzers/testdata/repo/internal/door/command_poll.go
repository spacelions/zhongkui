package door

// PollCommand is the piece that command_poll.go may declare.
type PollCommand struct{}

// Extra is a shape outside types.go.
type Extra struct{}

// pollCommand is spelled as the piece, but unexported.
type pollCommand struct{}

// Pollcommand is the piece with its suffix in the wrong case.
type Pollcommand struct{}
