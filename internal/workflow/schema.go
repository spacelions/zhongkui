// Package workflow holds zk's review rules that need no files, network, or
// outside programs: given the facts of a step, it returns the decision.
//
// A reviewer finishes a review by handing in a structured JSON file (the
// result form) that holds its verdict, new items that must change, answers
// on earlier open items, and the review text. Pull request reviews also list
// every acceptance criterion and whether a security review is needed.
//
// This file defines those result form types, embeds the two JSON Schema
// files that describe them, and checks that a run's form settings are valid.
package workflow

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
	FormReview               = "zk review"
	FormSecurityReview       = "zk security review"
	FormVersion              = 1
	VerdictChangesNeeded     = "changes needed"
	VerdictNothingMustChange = "nothing must change"
	MaxFormBytes             = 1 << 20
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

// FormSpec describes the exact result form a review run must return.
type FormSpec struct {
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

// FormResult is a validated review result returned by a reviewer.
type FormResult struct {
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

// FormSchema returns a copy of the embedded JSON Schema for form and version.
func FormSchema(form string, version int) ([]byte, error) {
	if err := checkFormContract(form, version); err != nil {
		return nil, err
	}
	if form == FormReview {
		return slices.Clone(reviewSchemaJSON), nil
	}
	return slices.Clone(securitySchemaJSON), nil
}

// ValidateFormSpec checks that spec names a supported form and valid inputs.
func ValidateFormSpec(spec FormSpec) error {
	if err := checkFormContract(spec.Form, spec.Version); err != nil {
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

func checkFormContract(form string, version int) error {
	if form != FormReview && form != FormSecurityReview {
		return fmt.Errorf("unsupported form %q", form)
	}
	if version != FormVersion {
		return fmt.Errorf("unsupported form version %d", version)
	}
	return nil
}

func checkEarlierSpec(spec FormSpec) error {
	seen := map[EarlierRef]struct{}{}
	for _, item := range spec.EarlierOpen {
		if item.Round < 1 || item.Round >= spec.Round || item.Number < 1 {
			return errors.New("earlier open item has invalid round or number")
		}
		if _, dup := seen[item]; dup {
			return errors.New("duplicate earlier open item")
		}
		seen[item] = struct{}{}
	}
	for _, r := range spec.ManualRounds {
		if r < 1 || r >= spec.Round {
			return errors.New("manual round must be earlier than current round")
		}
	}
	return nil
}

func checkCriteriaSpec(spec FormSpec) error {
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
