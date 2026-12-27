// Package assemble turns plain domain facts into inputs, steps and decisions
// on top of internal/workflow and internal/check with zero I/O. Domain-specific
// assembly lives in subpackages such as issue and pullrequest.
//
// fact.go defines the shared fact-presence vocabulary used across domains.
package assemble

import "time"

// Presence distinguishes a known fact from confirmed absence or unavailable
// evidence.
type Presence string

const (
	// Known means the observation succeeded and Value is authoritative.
	Known Presence = "known"
	// Absent means the observation confirmed the fact does not exist.
	Absent Presence = "absent"
	// Unavailable means the fact was not read, failed or is incomplete.
	Unavailable Presence = "unavailable"
)

// Fact pairs a typed value with whether it is known, absent or unavailable.
type Fact[T any] struct {
	Presence Presence
	Value    T
	Reason   string
	Due      time.Time
}
