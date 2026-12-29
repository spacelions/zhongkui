// Package inside is what stands behind the door.
package inside

import "errors"

// T is a type from behind the door.
type T struct{}

// Constraint is a constraint from behind the door.
type Constraint interface{ ~int }

// Err is an error from behind the door.
var Err = errors.New("from behind the door")

// Status is a scalar type from behind the door.
type Status string
