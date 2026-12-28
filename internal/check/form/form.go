// form.go reads a reviewer's JSON result form and checks that it matches the
// rules for that round: exact form name and version, numbered must-change
// items, every earlier open item answered, a verdict that agrees with open
// items, acceptance criteria and security answer when required, a 60,000
// character limit, no forged zk receipt marker, and the expected opening
// heading lines.

package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var receiptMarkerPattern = regexp.MustCompile(`(?i)<!--\s*zk[-:]`)

type wireEarlier struct {
	Round   int    `json:"round"`
	Number  int    `json:"number"`
	Settled *bool  `json:"settled"`
	Why     string `json:"why"`
}

type wireBaseForm struct {
	Form       string        `json:"form"`
	Version    int           `json:"version"`
	Verdict    string        `json:"verdict"`
	MustChange []MustChange  `json:"must_change"`
	Earlier    []wireEarlier `json:"earlier"`
	Text       string        `json:"text"`
}

type wireReviewForm struct {
	wireBaseForm
	Criteria       []Criterion     `json:"criteria"`
	SecurityReview *SecurityAnswer `json:"security_review"`
}

// Validate strictly decodes raw and validates it against spec.
func Validate(spec Spec, raw []byte) (Result, error) {
	if err := ValidateSpec(spec); err != nil {
		return Result{}, err
	}
	if len(raw) > MaxBytes {
		return Result{}, errors.New("result exceeds 1 MiB limit")
	}
	res, err := decodeForm(spec.Form, raw)
	if err != nil {
		return Result{}, err
	}
	if err := validateFormBody(spec, res); err != nil {
		return Result{}, err
	}
	return res, nil
}

func decodeForm(name string, raw []byte) (Result, error) {
	if name == Review {
		var w wireReviewForm
		if err := decodeStrict(raw, &w); err != nil {
			return Result{}, err
		}
		if w.Criteria == nil || w.SecurityReview == nil {
			return Result{}, errors.New(
				"missing required criteria or security_review",
			)
		}
		return toResult(w.wireBaseForm, w.Criteria, w.SecurityReview)
	}
	var w wireBaseForm
	if err := decodeStrict(raw, &w); err != nil {
		return Result{}, err
	}
	return toResult(w, nil, nil)
}

func decodeStrict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON object")
	}
	return nil
}

func toResult(
	w wireBaseForm, criteria []Criterion, sec *SecurityAnswer,
) (Result, error) {
	if w.MustChange == nil || w.Earlier == nil {
		return Result{}, errors.New(
			"missing required must_change or earlier",
		)
	}
	earlier := make([]EarlierStatus, len(w.Earlier))
	for i, e := range w.Earlier {
		if e.Settled == nil {
			return Result{}, fmt.Errorf("earlier[%d]: missing settled", i)
		}
		earlier[i] = EarlierStatus{
			Round: e.Round, Number: e.Number, Settled: *e.Settled, Why: e.Why,
		}
	}
	return Result{
		Form: w.Form, Version: w.Version, Verdict: w.Verdict,
		MustChange: w.MustChange, Earlier: earlier,
		Criteria: criteria, SecurityReview: sec, Text: w.Text,
	}, nil
}

func validateFormBody(spec Spec, res Result) error {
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
	if spec.Form == Review {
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

func validateEarlier(spec Spec, items []EarlierStatus) error {
	required := map[EarlierRef]bool{}
	for _, ref := range spec.EarlierOpen {
		required[ref] = false
	}
	seen := map[EarlierRef]struct{}{}
	for i, item := range items {
		if item.Round < 1 || item.Round == spec.Round ||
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

func validateCriteria(spec Spec, items []Criterion) error {
	seen := map[string]struct{}{}
	for i, item := range items {
		if !singleLineNonEmpty(item.Criterion) ||
			strings.TrimSpace(item.Why) == "" {
			return fmt.Errorf("criteria[%d]: invalid criterion or why", i)
		}
		switch item.State {
		case "proved", "not proved", "after the merge", "not in this pull request":
		default:
			return fmt.Errorf("criteria[%d]: invalid state %q", i, item.State)
		}
		if _, dup := seen[item.Criterion]; dup {
			return fmt.Errorf("criteria[%d]: duplicate %q", i, item.Criterion)
		}
		seen[item.Criterion] = struct{}{}
	}
	return checkCriteriaSet(spec, seen)
}

func checkCriteriaSet(spec Spec, seen map[string]struct{}) error {
	if !spec.HasIssue || (len(spec.Criteria) == 0 && !spec.UnnumberedCriteria) {
		if len(seen) > 0 {
			return errors.New("criteria must be empty when none are declared")
		}
		return nil
	}
	if len(spec.Criteria) == 0 {
		if len(seen) == 0 {
			return errors.New("unnumbered criteria require at least one entry")
		}
		return nil
	}
	for _, want := range spec.Criteria {
		if _, ok := seen[want]; !ok {
			return fmt.Errorf("criteria: missing %q", want)
		}
	}
	if len(seen) != len(spec.Criteria) {
		return errors.New("criteria contains unexpected entries")
	}
	return nil
}

func validateSecurity(sec *SecurityAnswer) error {
	switch sec.Needed {
	case "yes", "no", "unsure":
	default:
		return fmt.Errorf("security_review: invalid needed %q", sec.Needed)
	}
	if strings.TrimSpace(sec.Why) == "" {
		return errors.New("security_review: why must not be empty")
	}
	return nil
}

func validateText(spec Spec, verdict, text string) error {
	if strings.TrimSpace(text) == "" ||
		utf8.RuneCountInString(text) > MaxReviewRunes {
		return errors.New("text must be 1 to 60000 characters")
	}
	if receiptMarkerPattern.MatchString(text) {
		return errors.New("text must not contain a zk receipt marker")
	}
	wantHeading := fmt.Sprintf("**Round %d review (%s)**",
		spec.Round, spec.Reviewer)
	if spec.Form == SecurityReview {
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

// ExtractVerdict reads a non-empty verdict string from raw JSON without
// requiring the full review form to pass validation.
func ExtractVerdict(raw []byte) (string, bool) {
	var partial struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(raw, &partial) != nil || partial.Verdict == "" {
		return "", false
	}
	return partial.Verdict, true
}
