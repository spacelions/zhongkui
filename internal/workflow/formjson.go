package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

const (
	maxJSONDepth = 64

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

func validateCriteria(spec FormSpec, items []Criterion) error {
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

func checkCriteriaSet(spec FormSpec, seen map[string]struct{}) error {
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

func unmarshalStrictForm(form string, raw []byte, out *FormResult) error {
	var top map[string]json.RawMessage
	err := json.Unmarshal(raw, &top)
	req := []string{
		"form", "version", "verdict", "must_change", "earlier", "text",
	}
	if form == FormReview {
		req = append(req, "criteria", "security_review")
	}
	if err == nil {
		err = requireExactKeys(top, req)
	}
	if err == nil {
		err = checkNestedKeys(form, top)
	}
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		err = dec.Decode(out)
	}
	return err
}

func checkNestedKeys(form string, top map[string]json.RawMessage) error {
	specs := []struct {
		name string
		keys []string
	}{
		{"must_change", []string{"number", "title"}},
		{"earlier", []string{"round", "number", "settled", "why"}},
	}
	if form == FormReview {
		specs = append(specs, struct {
			name string
			keys []string
		}{"criteria", []string{"criterion", "state", "why"}})
	}
	for _, s := range specs {
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(top[s.name], &items); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		for i, obj := range items {
			if err := requireExactKeys(obj, s.keys); err != nil {
				return fmt.Errorf("%s[%d]: %w", s.name, i, err)
			}
		}
	}
	if form != FormReview {
		return nil
	}
	var sec map[string]json.RawMessage
	if err := json.Unmarshal(top["security_review"], &sec); err != nil {
		return fmt.Errorf("security_review: %w", err)
	}
	if err := requireExactKeys(sec, []string{"needed", "why"}); err != nil {
		return fmt.Errorf("security_review: %w", err)
	}
	return nil
}

func requireExactKeys(obj map[string]json.RawMessage, req []string) error {
	for k := range obj {
		if !slices.Contains(req, k) {
			return fmt.Errorf("unknown key %q", k)
		}
	}
	for _, k := range req {
		v, ok := obj[k]
		if !ok || string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("missing or null required key %q", k)
		}
	}
	return nil
}

func checkFormJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return errors.New("expected a JSON object")
	}
	if err := scanFormObject(dec, 1); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON object")
	}
	return nil
}

func scanFormObject(dec *json.Decoder, depth int) error {
	if depth > maxJSONDepth {
		return errors.New("JSON nesting too deep")
	}
	seen := map[string]struct{}{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid JSON: %w", err)
		}
		key, _ := tok.(string)
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = struct{}{}
		if err := scanFormValue(dec, depth+1); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func scanFormValue(dec *json.Decoder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if delim == '{' {
		return scanFormObject(dec, depth)
	}
	if depth > maxJSONDepth {
		return errors.New("JSON nesting too deep")
	}
	for dec.More() {
		if err := scanFormValue(dec, depth+1); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func singleLineNonEmpty(s string) bool {
	return strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, func(r rune) bool {
			return r == '\n' || r == '\r' || unicode.Is(unicode.Cc, r)
		})
}
