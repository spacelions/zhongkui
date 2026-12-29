// Package tables stands in for the store's way into bun.
package tables

import "github.com/uptrace/bun"

// Write is a type of a package below the store.
type Write struct{}

// Made returns a Write, so a door can let it out without naming it.
func Made() Write { return Write{} }

// DB returns bun's handle, so a door can let it out without naming it.
func DB() bun.IDB { return nil }
