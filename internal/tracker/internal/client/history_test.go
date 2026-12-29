package client

import (
	"net/http"
	"strings"
	"testing"
)

// TestHistories checks that the history of each issue is read, and that a
// response that leaves out an issue, its ID or its entries, or that is no
// response, is an error.
func TestHistories(t *testing.T) {
	list := func(nodes string) string {
		return `{"data":{"list":{"pageInfo":{},"nodes":[` + nodes + `]}}}`
	}
	const a = `{"id":"a","history":{"nodes":[{"toTitle":"t",` +
		`"toPriority":0}]}}`
	api, client := fake(t)
	api.Respond(http.StatusOK, list(a+`,{"id":"b","history":{"nodes":[]}}`))
	got, err := client.Histories(t.Context(), "lin_api_fake", []string{"a", "b"})
	if err != nil || len(got["a"]) != 1 || got["a"][0].ToTitle != "t" ||
		got["a"][0].ToPriority == nil || len(got["b"]) != 0 {
		t.Fatal(got, err)
	}
	sent := api.Take()[0].String()
	for _, want := range []string{`"in": [`, `"a"`, "sourceActor"} {
		if !strings.Contains(sent, want) {
			t.Error("not asked:", want, sent)
		}
	}
	for name, nodes := range map[string]string{
		"an issue left out": a,
		"without its ID":    a + `,{"history":{"nodes":[]}}`,
		"without history":   a + `,{"id":"b"}`,
		"without entries":   a + `,{"id":"b","history":{}}`,
		"a null":            a + `,null`,
	} {
		api.Respond(http.StatusOK, list(nodes))
		got, err := client.Histories(
			t.Context(), "lin_api_fake", []string{"a", "b"},
		)
		if got != nil || err == nil || err.Error() != "asking Linear for "+
			"the history of issues: the response leaves out an issue or its "+
			"history" {
			t.Error(name, got, err)
		}
	}
	api.Respond(http.StatusInternalServerError, "{}")
	got, err = client.Histories(t.Context(), "lin_api_fake", []string{"a"})
	if got != nil || err == nil || !strings.Contains(err.Error(), "500") {
		t.Error(got, err)
	}
}
