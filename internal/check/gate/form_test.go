package gate

import (
	"encoding/json"
	"strings"
	"testing"
)

func reviewSpec() FormSpec {
	return FormSpec{
		Form:         FormReview,
		Version:      FormVersion,
		Reviewer:     "Gemini",
		Round:        2,
		EarlierOpen:  []EarlierRef{{Round: 1, Number: 2}},
		ManualRounds: []int{1},
		HasIssue:     true,
		Criteria:     []string{"AC1", "AC2"},
	}
}

func securitySpec() FormSpec {
	return FormSpec{
		Form:     FormSecurityReview,
		Version:  FormVersion,
		Reviewer: "Gemini",
		Round:    2,
	}
}

func validReviewJSON() string {
	return `{
		"form": "zk review",
		"version": 1,
		"verdict": "changes needed",
		"must_change": [{"number": 1, "title": "Fix race condition"}],
		"earlier": [
			{"round": 1, "number": 2, "settled": true, "why": "Test added"},
			{"round": 1, "number": 3, "settled": true, "why": "Manual note"}
		],
		"criteria": [
			{"criterion": "AC1", "state": "proved", "why": "Covered by e2e"},
			{"criterion": "AC2", "state": "after the merge", "why": "GH rule"}
		],
		"security_review": {"needed": "yes", "why": "Runs outside command"},
		"text": "**Round 2 review (Gemini)**\n**Changes needed**\n\n1. Fix"
	}`
}

func validSecurityJSON() string {
	return `{
		"form": "zk security review",
		"version": 1,
		"verdict": "nothing must change",
		"must_change": [],
		"earlier": [],
		"text": "**Round 2 security review (Gemini)**\n**Nothing must change**"
	}`
}

func TestFormSchema(t *testing.T) {
	rev, err := FormSchema(FormReview, 1)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rev, &doc); err != nil {
		t.Fatal(err)
	}
	props, ok := doc["properties"].(map[string]any)
	if !ok || props["criteria"] == nil || props["security_review"] == nil ||
		doc["title"] == "" || doc["description"] == "" {
		t.Errorf("review schema missing fields: %s", rev)
	}
	rev[0] = 'X'
	if fresh, err := FormSchema(FormReview, 1); err != nil || fresh[0] != '{' {
		t.Errorf("FormSchema returned aliased slice: err=%v", err)
	}

	sec, err := FormSchema(FormSecurityReview, 1)
	if err != nil {
		t.Fatal(err)
	}
	doc = nil
	if err := json.Unmarshal(sec, &doc); err != nil {
		t.Fatal(err)
	}
	props, ok = doc["properties"].(map[string]any)
	if !ok || props["criteria"] != nil || props["security_review"] != nil ||
		doc["title"] == "" || doc["description"] == "" {
		t.Errorf("security schema must omit review fields: %s", sec)
	}

	if _, err := FormSchema("other", 1); err == nil {
		t.Error("expected error for unsupported form")
	}
	if _, err := FormSchema(FormReview, 2); err == nil {
		t.Error("expected error for unsupported version")
	}
}

func TestValidateFormValid(t *testing.T) {
	res, err := ValidateForm(reviewSpec(), []byte(validReviewJSON()))
	if err != nil {
		t.Fatalf("valid review rejected: %v", err)
	}
	if res.Verdict != VerdictChangesNeeded || len(res.MustChange) != 1 ||
		res.SecurityReview == nil || res.SecurityReview.Needed != "yes" {
		t.Errorf("unexpected decoded review: %+v", res)
	}

	sec, err := ValidateForm(securitySpec(), []byte(validSecurityJSON()))
	if err != nil {
		t.Fatalf("valid security review rejected: %v", err)
	}
	if sec.Verdict != VerdictNothingMustChange || sec.SecurityReview != nil ||
		len(sec.Criteria) != 0 {
		t.Errorf("unexpected decoded security review: %+v", sec)
	}

	noIssue := FormSpec{
		Form: FormReview, Version: 1, Reviewer: "Gemini", Round: 1,
	}
	rawNoIssue := `{"form":"zk review","version":1,` +
		`"verdict":"nothing must change","must_change":[],"earlier":[],` +
		`"criteria":[],"security_review":{"needed":"no","why":"Doc helper"},` +
		`"text":"**Round 1 review (Gemini)**\n**Nothing must change**\nNone"}`
	if _, err := ValidateForm(noIssue, []byte(rawNoIssue)); err != nil {
		t.Fatalf("issue-less review rejected: %v", err)
	}

	unnum := FormSpec{
		Form: FormReview, Version: 1, Reviewer: "Gemini", Round: 1,
		HasIssue: true, UnnumberedCriteria: true,
	}
	rawUnnum := `{"form":"zk review","version":1,` +
		`"verdict":"nothing must change","must_change":[],"earlier":[],` +
		`"criteria":[{"criterion":"First","state":"not proved","why":"Gap"},` +
		`{"criterion":"Next","state":"not in this pull request","why":"PR4"}],` +
		`"security_review":{"needed":"unsure","why":"Check"},` +
		`"text":"**Round 1 review (Gemini)**\n**Nothing must change**\nDone"}`
	if _, err := ValidateForm(unnum, []byte(rawUnnum)); err != nil {
		t.Fatalf("unnumbered review rejected: %v", err)
	}

	// Returning to an earlier committed input reuses its lower round number
	// while still accounting for open findings and manual rounds from higher
	// rounds (round > spec.Round is valid; round == spec.Round is refused).
	reusedLowerRound := FormSpec{
		Form:         FormSecurityReview,
		Version:      FormVersion,
		Reviewer:     "Gemini",
		Round:        1,
		EarlierOpen:  []EarlierRef{{Round: 2, Number: 1}},
		ManualRounds: []int{3},
	}
	rawReused := `{"form":"zk security review","version":1,` +
		`"verdict":"nothing must change","must_change":[],` +
		`"earlier":[` +
		`{"round":2,"number":1,"settled":true,"why":"Fixed on c1"},` +
		`{"round":3,"number":1,"settled":true,"why":"Manual note settled"}],` +
		`"text":"**Round 1 security review (Gemini)**\n` +
		`**Nothing must change**\nSettled."}`
	if _, err := ValidateForm(reusedLowerRound, []byte(rawReused)); err != nil {
		t.Fatalf("higher earlier/manual round rejected: %v", err)
	}
}

func TestValidateFormSpecErrors(t *testing.T) {
	badSpecs := map[string]FormSpec{
		"bad form": {Form: "bad", Version: 1, Reviewer: "G", Round: 1},
		"bad version": {
			Form: FormReview, Version: 9, Reviewer: "G", Round: 1,
		},
		"empty reviewer": {Form: FormReview, Version: 1, Round: 1},
		"multiline reviewer": {
			Form: FormReview, Version: 1, Reviewer: "G\n2", Round: 1,
		},
		"zero round": {Form: FormReview, Version: 1, Reviewer: "G", Round: 0},
		"earlier open bad round": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 2,
			EarlierOpen: []EarlierRef{{Round: 2, Number: 1}},
		},
		"earlier open dup": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 2,
			EarlierOpen: []EarlierRef{
				{Round: 1, Number: 1}, {Round: 1, Number: 1},
			},
		},
		"manual round not earlier": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 2,
			ManualRounds: []int{2},
		},
		"issue-less with criteria": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 1,
			Criteria: []string{"AC1"},
		},
		"issue-less unnumbered": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 1,
			UnnumberedCriteria: true,
		},
		"blank criterion ID": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 1,
			HasIssue: true, Criteria: []string{" "},
		},
		"duplicate criterion ID": {
			Form: FormReview, Version: 1, Reviewer: "G", Round: 1,
			HasIssue: true, Criteria: []string{"AC1", "AC1"},
		},
	}
	for name, spec := range badSpecs {
		t.Run(name, func(t *testing.T) {
			if _, err := ValidateForm(
				spec, []byte(validReviewJSON()),
			); err == nil {
				t.Errorf("spec %s unexpectedly passed", name)
			}
		})
	}
}

func TestValidateFormJSONErrors(t *testing.T) {
	spec := securitySpec()
	secHead := `"text":"**Round 2 security review (Gemini)**\n`
	secNone := secHead + `**Nothing must change**"`
	secNeed := secHead + `**Changes needed**"`
	cases := map[string][]byte{
		"exceeds 1 MiB": make([]byte, MaxFormBytes+1),
		"empty":         []byte(""),
		"non-object":    []byte(`[]`),
		"null":          []byte(`null`),
		"truncated":     []byte(`{"form":`),
		"trailing obj":  []byte(validSecurityJSON() + `{}`),
		"trailing num":  []byte(validSecurityJSON() + ` 123`),
		"unknown key": []byte(`{"form":"zk security review","version":1,` +
			`"verdict":"nothing must change","must_change":[],"earlier":[],` +
			`"commit_id":"abc",` + secNone + `}`),
		"missing text": []byte(`{"form":"zk security review","version":1,` +
			`"verdict":"nothing must change","must_change":[],"earlier":[]}`),
		"null must_change": []byte(`{"form":"zk security review","version":1,` +
			`"verdict":"nothing must change","must_change":null,` +
			`"earlier":[],` + secNone + `}`),
		"missing earlier": []byte(`{"form":"zk security review","version":1,` +
			`"verdict":"nothing must change","must_change":[],` +
			secNone + `}`),
		"missing settled": []byte(`{"form":"zk security review","version":1,` +
			`"verdict":"nothing must change","must_change":[],` +
			`"earlier":[{"round":1,"number":1,"why":"ok"}],` + secNone + `}`),
		"security has criteria": []byte(`{"form":"zk security review",` +
			`"version":1,"verdict":"nothing must change","must_change":[],` +
			`"earlier":[],"criteria":[],` + secNone + `}`),
		"security has security_review": []byte(`{"form":"zk security review",` +
			`"version":1,"verdict":"nothing must change","must_change":[],` +
			`"earlier":[],"security_review":{"needed":"no","why":"x"},` +
			secNone + `}`),
		"must_change not array": []byte(`{"form":"zk security review",` +
			`"version":1,"verdict":"nothing must change","must_change":{},` +
			`"earlier":[],` + secNone + `}`),
		"must_change extra key": []byte(`{"form":"zk security review",` +
			`"version":1,"verdict":"changes needed",` +
			`"must_change":[{"number":1,"title":"x","extra":1}],` +
			`"earlier":[],` + secNeed + `}`),
		"version float": []byte(`{"form":"zk security review","version":1.5,` +
			`"verdict":"nothing must change","must_change":[],"earlier":[],` +
			secNone + `}`),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ValidateForm(spec, raw); err == nil {
				t.Errorf("case %s unexpectedly passed", name)
			}
		})
	}

	secProp := `"security_review": ` +
		`{"needed": "yes", "why": "Runs outside command"}`
	reviewCases := map[string]string{
		"non-object security_review": strings.Replace(
			validReviewJSON(), secProp, `"security_review": []`, 1,
		),
		"null security_review": strings.Replace(
			validReviewJSON(), secProp, `"security_review": null`, 1,
		),
		"extra key in security_review": strings.Replace(
			validReviewJSON(), secProp,
			`"security_review": {"needed": "yes", "why": "x", "extra": 1}`, 1,
		),
		"missing criteria": `{"form":"zk review","version":1,` +
			`"verdict":"nothing must change","must_change":[],"earlier":[],` +
			`"security_review":{"needed":"no","why":"ok"},` +
			`"text":"**Round 2 review (Gemini)**\n**Nothing must change**"}`,
	}
	for name, raw := range reviewCases {
		t.Run(name, func(t *testing.T) {
			if _, err := ValidateForm(reviewSpec(), []byte(raw)); err == nil {
				t.Errorf("review case %s unexpectedly passed", name)
			}
		})
	}
}

func TestValidateFormSemanticErrors(t *testing.T) {
	sec := securitySpec()
	rev := reviewSpec()
	secBase := `{"form":"zk security review","version":1,`
	secHead := `**Round 2 security review (Gemini)**\n`
	longText := secHead + `**Nothing must change**\n` +
		strings.Repeat("a", MaxReviewRunes)

	cases := map[string]struct {
		spec FormSpec
		raw  string
	}{
		"wrong form name": {
			spec: sec,
			raw: strings.Replace(
				validSecurityJSON(), "zk security review", "zk review", 1,
			),
		},
		"wrong version": {
			spec: sec,
			raw: strings.Replace(
				validSecurityJSON(), `"version": 1`, `"version": 2`, 1,
			),
		},
		"non-consecutive must_change": {
			spec: sec,
			raw: secBase + `"verdict":"changes needed",` +
				`"must_change":[{"number":2,"title":"bad"}],"earlier":[],` +
				`"text":"` + secHead + `**Changes needed**"}`,
		},
		"multiline must_change title": {
			spec: sec,
			raw: secBase + `"verdict":"changes needed",` +
				`"must_change":[{"number":1,"title":"l1\nl2"}],"earlier":[],` +
				`"text":"` + secHead + `**Changes needed**"}`,
		},
		"earlier bad round": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],` +
				`"earlier":[{"round":2,"number":1,"settled":true,"why":"ok"}],` +
				`"text":"` + secHead + `**Nothing must change**"}`,
		},
		"earlier empty why": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],` +
				`"earlier":[{"round":1,"number":1,"settled":true,"why":" "}],` +
				`"text":"` + secHead + `**Nothing must change**"}`,
		},
		"earlier duplicate": {
			spec: rev,
			raw: strings.Replace(validReviewJSON(),
				`{"round": 1, "number": 3, "settled": true, "why": "Manual note"}`,
				`{"round": 1, "number": 2, "settled": true, "why": "Dup"}`, 1),
		},
		"earlier unexpected non-manual round": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],` +
				`"earlier":[{"round":1,"number":9,"settled":true,"why":"ok"}],` +
				`"text":"` + secHead + `**Nothing must change**"}`,
		},
		"earlier missing open item": {
			spec: FormSpec{
				Form: FormSecurityReview, Version: 1, Reviewer: "Gemini",
				Round: 2, EarlierOpen: []EarlierRef{{Round: 1, Number: 1}},
			},
			raw: validSecurityJSON(),
		},
		"invalid verdict": {
			spec: sec,
			raw: strings.Replace(
				validSecurityJSON(), "nothing must change", "pass", 1,
			),
		},
		"changes needed with no open findings": {
			spec: sec,
			raw: secBase + `"verdict":"changes needed",` +
				`"must_change":[],"earlier":[],` +
				`"text":"` + secHead + `**Changes needed**"}`,
		},
		"nothing must change with unsettled earlier": {
			spec: FormSpec{
				Form: FormSecurityReview, Version: 1, Reviewer: "Gemini",
				Round: 2, EarlierOpen: []EarlierRef{{Round: 1, Number: 1}},
			},
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],` +
				`"earlier":[{"round":1,"number":1,"settled":false,"why":"open"}],` +
				`"text":"` + secHead + `**Nothing must change**"}`,
		},
		"criterion empty why": {
			spec: rev,
			raw: strings.Replace(
				validReviewJSON(), `"why": "Covered by e2e"`, `"why": " "`, 1,
			),
		},
		"criterion invalid state": {
			spec: rev,
			raw: strings.Replace(
				validReviewJSON(), `"state": "proved"`, `"state": "maybe"`, 1,
			),
		},
		"criterion duplicate": {
			spec: rev,
			raw: strings.Replace(
				validReviewJSON(), `"criterion": "AC2"`, `"criterion": "AC1"`, 1,
			),
		},
		"criterion missing": {
			spec: FormSpec{
				Form:         FormReview,
				Version:      1,
				Reviewer:     "Gemini",
				Round:        2,
				EarlierOpen:  []EarlierRef{{Round: 1, Number: 2}},
				ManualRounds: []int{1},
				HasIssue:     true,
				Criteria:     []string{"AC1", "AC2", "AC3"},
			},
			raw: validReviewJSON(),
		},
		"criterion unexpected": {
			spec: FormSpec{
				Form:         FormReview,
				Version:      1,
				Reviewer:     "Gemini",
				Round:        2,
				EarlierOpen:  []EarlierRef{{Round: 1, Number: 2}},
				ManualRounds: []int{1},
				HasIssue:     true,
				Criteria:     []string{"AC1"},
			},
			raw: validReviewJSON(),
		},
		"invented criteria when issue-less": {
			spec: FormSpec{
				Form:         FormReview,
				Version:      1,
				Reviewer:     "Gemini",
				Round:        2,
				EarlierOpen:  []EarlierRef{{Round: 1, Number: 2}},
				ManualRounds: []int{1},
				HasIssue:     false,
			},
			raw: validReviewJSON(),
		},
		"empty unnumbered criteria": {
			spec: FormSpec{
				Form: FormReview, Version: 1, Reviewer: "Gemini", Round: 1,
				HasIssue: true, UnnumberedCriteria: true,
			},
			raw: `{"form":"zk review","version":1,` +
				`"verdict":"nothing must change","must_change":[],"earlier":[],` +
				`"criteria":[],"security_review":{"needed":"no","why":"none"},` +
				`"text":"**Round 1 review (Gemini)**\n**Nothing must change**"}`,
		},
		"invalid security needed": {
			spec: rev,
			raw: strings.Replace(
				validReviewJSON(), `"needed": "yes"`, `"needed": "always"`, 1,
			),
		},
		"empty security why": {
			spec: rev,
			raw: strings.Replace(
				validReviewJSON(), `"why": "Runs outside command"`,
				`"why": ""`, 1,
			),
		},
		"empty text": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],"earlier":[],"text":"   "}`,
		},
		"over 60000 chars text": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],"earlier":[],"text":"` + longText + `"}`,
		},
		"embedded zk receipt marker": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],"earlier":[],` +
				`"text":"` + secHead + `**Nothing must change**\n` +
				ReceiptMarkerPrefix + `abc -->"}`,
		},
		"wrong heading": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],"earlier":[],` +
				`"text":"**Round 1 security review (Gemini)**\n` +
				`**Nothing must change**"}`,
		},
		"wrong verdict line": {
			spec: sec,
			raw: secBase + `"verdict":"nothing must change",` +
				`"must_change":[],"earlier":[],` +
				`"text":"` + secHead + `**Changes needed**"}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ValidateForm(tc.spec, []byte(tc.raw)); err == nil {
				t.Errorf("case %s unexpectedly passed", name)
			}
		})
	}
}
