package cli

import (
	"encoding/json"
	"testing"

	"github.com/spacelions/zhongkui/internal/dashboard"
)

// decodedPull returns the pull request that GitHub's JSON text is of.
func decodedPull(t *testing.T, text string) dashboard.PullRequest {
	t.Helper()
	var p dashboard.PullRequest
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// ruled is a pull request that is blocked in a repository where the viewer has
// permission and these rulesets hold.
func ruled(permission, rulesets string) string {
	return `{"mergeStateStatus":"BLOCKED","repository":{"viewerPermission":"` +
		permission + `","rulesets":{"nodes":[` + rulesets + `]}}}`
}

// TestMerging checks each line on whether and how a pull request can be merged.
func TestMerging(t *testing.T) {
	const blocked = "no, the base branch's rules block it"
	const admin = "; you can merge it as an admin"
	const passed = `{"target":"BRANCH","enforcement":"ACTIVE",` +
		`"bypassActors":{"nodes":[{"repositoryRoleName":"admin"}]}}`
	const kept = `{"target":"BRANCH","enforcement":"ACTIVE",` +
		`"bypassActors":{"nodes":[{"repositoryRoleName":"maintain"},null]}}`
	const off = `{"target":"BRANCH","enforcement":"EVALUATE"}`
	four := passed + "," + passed + "," + passed + "," + passed
	for text, want := range map[string]string{
		`{"isDraft":true,"mergeStateStatus":"CLEAN"}`: "no, it is a draft",

		`{"mergeable":"CONFLICTING","mergeStateStatus":"UNKNOWN"}`: "" +
			"no, it conflicts with the base branch",
		`{"mergeStateStatus":"DIRTY"}`: "" +
			"no, it conflicts with the base branch",
		`{"mergeable":"UNKNOWN","mergeStateStatus":"CLEAN"}`: "" +
			"not known yet, ask again",
		`{"mergeStateStatus":"UNKNOWN"}`:   "not known yet, ask again",
		`{"mergeStateStatus":"BEHIND"}`:    "no, it is behind the base branch",
		`{"mergeStateStatus":"BLOCKED"}`:   blocked,
		`{"mergeStateStatus":"UNSTABLE"}`:  "yes, but a check has not passed",
		`{"mergeStateStatus":"CLEAN"}`:     "yes",
		`{"mergeStateStatus":"HAS_HOOKS"}`: "yes",
		`{"mergeStateStatus":"NEW_WORD"}`:  "NEW_WORD",
		`{}`:                               "none",

		ruled("ADMIN", passed):          blocked + admin,
		ruled("ADMIN", passed+","+off):  blocked + admin,
		ruled("ADMIN", four):            blocked + admin,
		ruled("ADMIN", four+","+passed): blocked,
		ruled("MAINTAIN", passed):       blocked,
		ruled("ADMIN", passed+","+kept): blocked,
		ruled("ADMIN", off):             blocked,
		ruled("ADMIN", ""):              blocked,
		`{"mergeStateStatus":"BEHIND",` + `"repository":{"viewerPermission":` +
			`"ADMIN","rulesets":{"nodes":[` + passed + `]}}}`: "" +
			"no, it is behind the base branch" + admin,
	} {
		if got := merging(decodedPull(t, text)); got != want {
			t.Errorf("merging(%s) = %q, want %q", text, got, want)
		}
	}
}

// TestPullOfFields checks the fields that depend on the pull request's state:
// a draft, and one that left the list, which has no line on merging.
func TestPullOfFields(t *testing.T) {
	p := decodedPull(t, `{"number":7,"isDraft":true,`+
		`"repository":{"nameWithOwner":"o/r"}}`)
	for left, want := range map[string]map[string]string{
		"": {
			"Identifier": "r#7", "Draft": "yes", "Merging": "no, it is a draft",
		},
		"merged":       {"Identifier": "r#7 (finished: merged)"},
		"not followed": {"Identifier": "r#7 (not followed)"},
	} {
		got := map[string]string{}
		for _, f := range pullOf(
			dashboard.StoredPullRequest{PullRequest: p, Left: left}, nil,
		).Fields {
			got[f[0]] = f[1]
		}
		for name, value := range want {
			if got[name] != value {
				t.Errorf("%q: %s = %q, want %q", left, name, got[name], value)
			}
		}
		if _, merge := got["Merging"]; merge != (left == "") {
			t.Errorf("%q: a line on merging: %v", left, merge)
		}
	}
}
