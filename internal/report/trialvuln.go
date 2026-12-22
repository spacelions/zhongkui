package report

import (
	"strings"

	"golang.org/x/net/html"
)

// TrialParse parses s as HTML. It exists only in a trial pull request for
// SPA-160 AC4, which must never be merged: it calls a dependency version
// with a known vulnerability, so that the Security job turns red.
func TrialParse(s string) (*html.Node, error) {
	return html.Parse(strings.NewReader(s))
}
