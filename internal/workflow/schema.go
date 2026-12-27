// Package workflow holds zk's pure review workflow decisions, including the
// versioned result form contracts and the combined permission and hand-in gate.
// It performs no I/O and imports no outside-world package.
package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

const (
	schemaHeader = `{"$schema":"https://json-schema.org/draft/2020-12/schema",` +
		`"type":"object","additionalProperties":false,`
	schemaCommonProps = `"verdict":{"type":"string","enum":["changes needed",` +
		`"nothing must change"]},"must_change":{"type":"array","items":{` +
		`"type":"object","additionalProperties":false,"required":["number",` +
		`"title"],"properties":{"number":{"type":"integer","minimum":1},` +
		`"title":{"type":"string","minLength":1}}}},"earlier":{"type":"array",` +
		`"items":{"type":"object","additionalProperties":false,"required":[` +
		`"round","number","settled","why"],"properties":{"round":{"type":` +
		`"integer","minimum":1},"number":{"type":"integer","minimum":1},` +
		`"settled":{"type":"boolean"},"why":{"type":"string","minLength":1}}}},` +
		`"text":{"type":"string","minLength":1,"maxLength":60000}`
	schemaReviewExtra = `,"criteria":{"type":"array","items":{"type":"object",` +
		`"additionalProperties":false,"required":["criterion","state","why"],` +
		`"properties":{"criterion":{"type":"string","minLength":1},"state":{` +
		`"type":"string","enum":["proved","not proved","after the merge",` +
		`"not in this pull request"]},"why":{"type":"string","minLength":1}}}},` +
		`"security_review":{"type":"object","additionalProperties":false,` +
		`"required":["needed","why"],"properties":{"needed":{"type":"string",` +
		`"enum":["yes","no","unsure"]},"why":{"type":"string","minLength":1}}}`
)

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

// FormSchema returns the formatted JSON Schema for form and version.
func FormSchema(form string, version int) ([]byte, error) {
	if err := checkFormContract(form, version); err != nil {
		return nil, err
	}
	req := `"form","version","verdict","must_change","earlier","text"`
	extra := ""
	if form == FormReview {
		req += `,"criteria","security_review"`
		extra = schemaReviewExtra
	}
	raw := fmt.Sprintf(`%s"required":[%s],"properties":{"form":{"type":`+
		`"string","const":%q},"version":{"type":"integer","const":%d},%s%s}}`,
		schemaHeader, req, form, version, schemaCommonProps, extra)
	var out bytes.Buffer
	err := json.Indent(&out, []byte(raw), "", "  ")
	return out.Bytes(), err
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
