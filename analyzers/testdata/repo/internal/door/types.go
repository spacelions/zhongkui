// Package door is a front door for the test of the front-door check. Its
// types.go lets a type from behind it out in each way that the check must
// find, and keeps two that are not a leak. It also lets the store out
// through two functions that take it but are no constructors, a type below
// the store out, named and by inference, and bun's handle out by inference.
package door

import (
	"example.com/repo/internal/door/internal"
	"example.com/repo/internal/door/internal/inside"
	"example.com/repo/internal/store"
	"example.com/repo/internal/store/tables"
)

// Result lets a type out through a function's result.
func Result() inside.T { return inside.T{} }

// Field lets a type out through an exported field.
type Field struct{ X inside.T }

// Promoted lets a type out through a field promoted from an unexported
// embedded struct.
type Promoted struct{ embedded }

type embedded struct{ Y inside.T }

// Method lets a type out through a method.
type Method struct{}

// Get returns a type from behind the door.
func (Method) Get() inside.T { return inside.T{} }

// Alias lets a type out as an alias.
type Alias = inside.T

// Constrained lets a type out through a type parameter's constraint.
func Constrained[V inside.Constraint](v V) V { return v }

// Box holds nothing of its own.
type Box[V any] struct{}

// Argument lets a type out as a type argument.
var Argument Box[inside.T]

// Variable lets a type out as a variable.
var Variable inside.T

// Hidden lets a type out through an unexported type that it returns.
func Hidden() hidden { return hidden{} }

type hidden struct{ Z inside.T }

// Err is set from behind the door, and its type is error: not a leak.
var Err = inside.Err

// Kept keeps a type from behind the door in an unexported field: not a leak.
type Kept struct{ kept inside.T }

// Posted lets a type out as what a struct type is defined as.
type Posted inside.T

// Status lets a type out as what a scalar type is defined as.
type Status inside.Status

// Rooted lets a type out from the package at the door's internal itself.
func Rooted() internal.Root { return internal.Root{} }

// Ignored is an alias that does not use its type parameter.
type Ignored[V any] = int

// Instance lets a type out as a generic alias's type argument.
var Instance Ignored[inside.T]

// Unused lets a type out through a generic alias's constraint.
type Unused[V inside.Constraint] = int

// Types is a shape spelled as its file's stem.
type Types struct{}

// NewTypes takes the store, but makes a shape, not a piece.
func NewTypes(store.Store) Types { return Types{} }

// Open takes the store and makes a piece, but is not named New….
func Open(store.Store) PullRequestsQuery { return PullRequestsQuery{} }

// Tabled lets out a type of a package below the store.
var Tabled tables.Write

// Inferred lets out a type of a package below the store, by inference.
var Inferred = tables.Made()

// Handle lets out bun's handle, by inference, though the door never imports
// bun.
var Handle = tables.DB()
