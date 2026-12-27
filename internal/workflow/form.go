// Package workflow holds zk's pure review workflow decisions, including the
// versioned result form contracts and the combined permission and hand-in gate.
// It performs no I/O and imports no outside-world package.
package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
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

var receiptMarkerPattern = regexp.MustCompile(`(?i)<!--\s*zk[-:]`)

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

// ValidateForm strictly decodes raw and validates it against spec.
func ValidateForm(spec FormSpec, raw []byte) (FormResult, error) {
	if err := ValidateFormSpec(spec); err != nil {
		return FormResult{}, err
	}
	if len(raw) > MaxFormBytes {
		return FormResult{}, errors.New("result exceeds 1 MiB limit")
	}
	if err := checkFormJSON(raw); err != nil {
		return FormResult{}, err
	}
	var res FormResult
	if err := unmarshalStrictForm(spec.Form, raw, &res); err != nil {
		return FormResult{}, err
	}
	if err := validateFormBody(spec, res); err != nil {
		return FormResult{}, err
	}
	return res, nil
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

func validateFormBody(spec FormSpec, res FormResult) error {
	if res.Form != spec.Form || res.Version != spec.Version {
		return fmt.Errorf("form %q v%d does not match %q v%d",
			res.Form, res.Version, spec.Form, spec.Version)
	}
	if err := validateMustChange(res.MustChange); err != nil {
		return err
	}
	if err := validateEarlier(spec, res.Earlier); err != nil {
		return err
	}
	if err := checkVerdict(res.Verdict, res.MustChange, res.Earlier); err != nil {
		return err
	}
	if spec.Form == FormReview {
		if err := validateCriteria(spec, res.Criteria); err != nil {
			return err
		}
		if err := validateSecurity(res.SecurityReview); err != nil {
			return err
		}
	}
	return validateText(spec, res.Verdict, res.Text)
}

func validateMustChange(items []MustChange) error {
	for i, item := range items {
		if item.Number != i+1 || !singleLineNonEmpty(item.Title) {
			return fmt.Errorf(
				"must_change[%d]: need number %d and single-line title", i, i+1,
			)
		}
	}
	return nil
}

func validateEarlier(spec FormSpec, items []EarlierStatus) error {
	required := map[EarlierRef]bool{}
	for _, ref := range spec.EarlierOpen {
		required[ref] = false
	}
	seen := map[EarlierRef]struct{}{}
	for i, item := range items {
		if item.Round < 1 || item.Round >= spec.Round ||
			item.Number < 1 || strings.TrimSpace(item.Why) == "" {
			return fmt.Errorf("earlier[%d]: invalid round, number or why", i)
		}
		ref := EarlierRef{Round: item.Round, Number: item.Number}
		if _, dup := seen[ref]; dup {
			return fmt.Errorf("earlier[%d]: duplicate item", i)
		}
		seen[ref] = struct{}{}
		if _, ok := required[ref]; ok {
			required[ref] = true
		} else if !slices.Contains(spec.ManualRounds, ref.Round) {
			return fmt.Errorf("earlier[%d]: unexpected item", i)
		}
	}
	for _, ref := range spec.EarlierOpen {
		if !required[ref] {
			return fmt.Errorf("earlier: missing round %d number %d",
				ref.Round, ref.Number)
		}
	}
	return nil
}

func checkVerdict(
	verdict string, mustChange []MustChange, earlier []EarlierStatus,
) error {
	if verdict != VerdictChangesNeeded && verdict != VerdictNothingMustChange {
		return fmt.Errorf("invalid verdict %q", verdict)
	}
	open := len(mustChange) > 0 || slices.ContainsFunc(earlier,
		func(e EarlierStatus) bool { return !e.Settled })
	if open != (verdict == VerdictChangesNeeded) {
		return errors.New("verdict does not match open must-change items")
	}
	return nil
}

func validateText(spec FormSpec, verdict, text string) error {
	if strings.TrimSpace(text) == "" ||
		utf8.RuneCountInString(text) > MaxReviewRunes {
		return errors.New("text must be 1 to 60000 characters")
	}
	if receiptMarkerPattern.MatchString(text) {
		return errors.New("text must not contain a zk receipt marker")
	}
	wantHeading := fmt.Sprintf("**Round %d review (%s)**",
		spec.Round, spec.Reviewer)
	if spec.Form == FormSecurityReview {
		wantHeading = fmt.Sprintf("**Round %d security review (%s)**",
			spec.Round, spec.Reviewer)
	}
	wantVerdict := "**Nothing must change**"
	if verdict == VerdictChangesNeeded {
		wantVerdict = "**Changes needed**"
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || lines[0] != wantHeading || lines[1] != wantVerdict {
		return fmt.Errorf("text must open with %q and %q",
			wantHeading, wantVerdict)
	}
	return nil
}
