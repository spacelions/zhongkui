// Package door is a front door for the test of BehindTheDoor. It lets a type
// from behind it out in each way that the check must find, and keeps two
// that are not a leak.
package door

import "example.com/door/internal/inside"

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
