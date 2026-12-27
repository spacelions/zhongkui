// Package form defines and validates the versioned JSON result forms handed in
// at the end of a review. It embeds the JSON Schema files for each supported
// form, reads no files from disk, and imports only the Go standard library.
//
// schema.go defines the form types, embedded schemas, and spec checks.
package form

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Supported versioned review result forms and limits.
const (
	Review                   = "zk review"
	SecurityReview           = "zk security review"
	Version                  = 1
	VerdictChangesNeeded     = "changes needed"
	VerdictNothingMustChange = "nothing must change"
	MaxBytes                 = 1 << 20
	MaxReviewRunes           = 60000
	ReceiptMarkerPrefix      = "<!-- zk:review-receipt:"
)

//go:embed review.schema.json
var reviewSchemaJSON []byte

//go:embed security.schema.json
var securitySchemaJSON []byte

// EarlierRef identifies one earlier open must-change item by round and number.
type EarlierRef struct {
	Round  int `json:"round"`
	Number int `json:"number"`
}

// Spec describes the exact result form a review run must return.
type Spec struct {
	Form               string       `json:"form"`
	Version            int          `json:"version"`
	Reviewer           string       `json:"reviewer"`
	Round              int          `json:"round"`
	EarlierOpen        []EarlierRef `json:"earlier_open,omitempty"`
	ManualRounds       []int        `json:"manual_rounds,omitempty"`
	HasIssue           bool         `json:"has_issue"`
	Criteria           []string     `json:"criteria,omitempty"`
	UnnumberedCriteria bool         `json:"unnumbered_criteria,omitempty"`
}

// Result is a validated review result returned by a reviewer.
type Result struct {
	Form           string          `json:"form"`
	Version        int             `json:"version"`
	Verdict        string          `json:"verdict"`
	MustChange     []MustChange    `json:"must_change"`
	Earlier        []EarlierStatus `json:"earlier"`
	Criteria       []Criterion     `json:"criteria,omitempty"`
	SecurityReview *SecurityAnswer `json:"security_review,omitempty"`
	Text           string          `json:"text"`
}

// MustChange is one new required change reported in the current round.
type MustChange struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// EarlierStatus accounts for one must-change item from an earlier round.
type EarlierStatus struct {
	Round   int    `json:"round"`
	Number  int    `json:"number"`
	Settled bool   `json:"settled"`
	Why     string `json:"why"`
}

// Criterion accounts for one acceptance criterion in a pull request review.
type Criterion struct {
	Criterion string `json:"criterion"`
	State     string `json:"state"`
	Why       string `json:"why"`
}

// SecurityAnswer says whether a security review is needed and why.
type SecurityAnswer struct {
	Needed string `json:"needed"`
	Why    string `json:"why"`
}

// Schema returns a copy of the embedded JSON Schema for name and version.
func Schema(name string, version int) ([]byte, error) {
	if err := checkContract(name, version); err != nil {
		return nil, err
	}
	if name == Review {
		return slices.Clone(reviewSchemaJSON), nil
	}
	return slices.Clone(securitySchemaJSON), nil
}

// ValidateSpec checks that spec names a supported form and valid inputs.
func ValidateSpec(spec Spec) error {
	if err := checkContract(spec.Form, spec.Version); err != nil {
		return err
	}
	if !singleLineNonEmpty(spec.Reviewer) || spec.Round < 1 {
		return errors.New("spec requires a nonempty single-line reviewer and " +
			"positive round")
	}
	if err := checkEarlierSpec(spec); err != nil {
		return err
	}
	return checkCriteriaSpec(spec)
}

func checkContract(name string, version int) error {
	if name != Review && name != SecurityReview {
		return fmt.Errorf("unsupported form %q", name)
	}
	if version != Version {
		return fmt.Errorf("unsupported form version %d", version)
	}
	return nil
}

func checkEarlierSpec(spec Spec) error {
	seen := map[EarlierRef]struct{}{}
	for _, item := range spec.EarlierOpen {
		if item.Round < 1 || item.Round == spec.Round || item.Number < 1 {
			return errors.New("earlier open item has invalid round or number")
		}
		if _, dup := seen[item]; dup {
			return errors.New("duplicate earlier open item")
		}
		seen[item] = struct{}{}
	}
	for _, r := range spec.ManualRounds {
		if r < 1 || r == spec.Round {
			return errors.New("manual round must differ from current round")
		}
	}
	return nil
}

func checkCriteriaSpec(spec Spec) error {
	if !spec.HasIssue && (len(spec.Criteria) > 0 || spec.UnnumberedCriteria) {
		return errors.New("issue-less review cannot declare criteria")
	}
	seen := map[string]struct{}{}
	for _, id := range spec.Criteria {
		if !singleLineNonEmpty(id) {
			return errors.New("criterion ID must be a nonempty single line")
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("duplicate criterion ID %q", id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

func singleLineNonEmpty(s string) bool {
	return strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, func(r rune) bool {
			return r == '\n' || r == '\r' || unicode.Is(unicode.Cc, r)
		})
}
