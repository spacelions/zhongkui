// Package bun stands in for the database library, with no network needed.
package bun

// IDB stands in for bun's database handle.
type IDB interface{ Exec() error }
