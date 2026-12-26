package linear

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// fake returns a fake Linear and a client of it.
func fake(t *testing.T) (*testutil.FakeAPI, Client) {
	t.Helper()
	api := testutil.NewFakeAPI(500, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return api, New(server.URL)
}

// list is an answer with a page of nodes, and what follows the list.
func list(nodes, pageInfo string) string {
	return `{"data":{"list":{"pageInfo":` + pageInfo +
		`,"nodes":[` + nodes + `]}}}`
}

const (
	last = `{"hasNextPage":false}`
	next = `{"hasNextPage":true,"endCursor":"c1"}`
)

// TestPages checks that a list is asked for page after page, each from where
// the one before ended.
func TestPages(t *testing.T) {
	api, client := fake(t)
	api.RespondOnce(200, list(`{"id":"1","name":"one"}`, next))
	api.RespondOnce(200, list(`{"id":"2","name":"two"}`, last))
	got, err := client.Projects(t.Context(), "a-key")
	want := []Project{{"1", "one"}, {"2", "two"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Projects = %v, %v; want %v", got, err, want)
	}
	requests := api.Take()
	if len(requests) != 2 ||
		strings.Contains(requests[0].String(), `"after"`) ||
		!strings.Contains(requests[1].String(), `"after": "c1"`) {
		t.Errorf("requests: %v", requests)
	}
}

// TestBrokenPages checks that an answer without a list or its nodes is an
// error, not an empty list, and so is a next page without a new cursor, which
// would never end.
func TestBrokenPages(t *testing.T) {
	const noList = "asking Linear for projects: the answer has no list"
	const noCursor = "asking Linear for projects: the answer's next page " +
		"has no new cursor"
	for _, c := range []struct {
		want    string
		answers []string
	}{
		{noList, []string{`{"data":{}}`}},
		{noList, []string{`{"data":null}`}},
		{noList, []string{`{"data":{"list":{"pageInfo":` + last + `}}}`}},
		{noCursor, []string{list("", `{"hasNextPage":true}`)}},
		{noCursor, []string{list("", next), list("", next)}},
		{noCursor, []string{
			list("", next),
			list("", `{"hasNextPage":true,"endCursor":"c2"}`),
			list("", next),
		}},
	} {
		api, client := fake(t)
		for _, answer := range c.answers {
			api.RespondOnce(200, answer)
		}
		got, err := client.Projects(t.Context(), "a-key")
		if got != nil || err == nil || err.Error() != c.want {
			t.Errorf("%v: %v, %v; want %q", c.answers, got, err, c.want)
		}
		if requests := api.Take(); len(requests) != len(c.answers) {
			t.Errorf("%v: %d requests", c.answers, len(requests))
		}
	}
}

// issue is an issue whose list of this name goes on when more is true.
func issue(id, name string, more bool, nodes string) string {
	goesOn := "false"
	if more {
		goesOn = "true"
	}
	return `{"id":"` + id + `","identifier":"SPA-` + id + `","` + name +
		`":{"pageInfo":{"hasNextPage":` + goesOn + `},"nodes":[` + nodes +
		`]}}`
}

// TestListsThatGoOn checks that an issue with a list that goes on, whichever of
// its lists it is, is asked for again alone, with more of each list, archived
// or not.
func TestListsThatGoOn(t *testing.T) {
	for name, entries := range map[string]func(Issue) int{
		"relations": func(i Issue) int { return len(i.Relations.Nodes) },
		"inverseRelations": func(i Issue) int {
			return len(i.InverseRelations.Nodes)
		},
		"attachments": func(i Issue) int { return len(i.Attachments.Nodes) },
		"comments":    func(i Issue) int { return len(i.Comments.Nodes) },
	} {
		api, client := fake(t)
		api.RespondOnce(200, list(
			issue("1", name, false, "")+","+issue("2", name, true, "{}"), last,
		))
		api.RespondOnce(200, list(issue("2", name, false, "{},{}"), last))
		got, err := client.OpenIssues(
			t.Context(), "a-key", []string{"p"}, time.Time{},
		)
		if err != nil || len(got) != 2 || got[1].Identifier != "SPA-2" ||
			entries(got[1]) != 2 {
			t.Errorf("%s: OpenIssues = %v, %v", name, got, err)
		}
		requests := api.Take()
		if len(requests) != 2 {
			t.Errorf("%s: %d requests, want 2", name, len(requests))
			continue
		}
		for i, want := range [][]string{
			{`"first": 25`, `"each": 30`, `"archived": false`, `"nin": [`},
			{`"first": 1` + "\n", `"each": 250`, `"archived": true`, `"2"`},
		} {
			for _, part := range want {
				if !strings.Contains(requests[i].String(), part) {
					t.Errorf("%s: request %d has no %s:\n%s",
						name, i, part, requests[i])
				}
			}
		}
	}
}

// TestListsNotWhole checks that an issue whose list still goes on, one that
// does not come back and a failure to ask again are errors.
func TestListsNotWhole(t *testing.T) {
	const notWhole = "asking Linear for issues: cannot get all of SPA-2"
	for want, again := range map[string]string{
		notWhole:       list(issue("2", "comments", true, ""), last),
		notWhole + " ": list("", last),
		"asking Linear for issues: the answer has no list": `{}`,
	} {
		api, client := fake(t)
		api.RespondOnce(200, list(issue("2", "comments", true, ""), last))
		api.RespondOnce(200, again)
		got, err := client.IssuesByID(t.Context(), "a-key", "2")
		if got != nil || err == nil || err.Error() != strings.TrimSpace(want) {
			t.Errorf("%s: %v, %v; want %q", again, got, err, want)
		}
	}
}

// TestIssuesNotWhole checks that an issue that is null or has no ID makes the
// answer an error, never a shorter list.
func TestIssuesNotWhole(t *testing.T) {
	const want = "asking Linear for issues: the answer has an issue without an ID"
	for _, node := range []string{"null", "{}", `{"id":""}`} {
		api := testutil.NewFakeAPI(200, `{"data":{"list":{"pageInfo":{},`+
			`"nodes":[{"id":"a"},`+node+`]}}}`)
		server := httptest.NewServer(api)
		t.Cleanup(server.Close)
		client := New(server.URL)
		open, err := client.OpenIssues(
			t.Context(), "a-key", []string{"p"}, time.Time{},
		)
		if open != nil || err == nil || err.Error() != want {
			t.Error(node, open, err)
		}
		byID, err := client.IssuesByID(t.Context(), "a-key", "a")
		if byID != nil || err == nil || err.Error() != want {
			t.Error(node, byID, err)
		}
	}
}

// TestChangedIssues checks that without a time only the unfinished issues are
// asked for, and with one also those that changed, or got a comment or a change
// to one, since then.
func TestChangedIssues(t *testing.T) {
	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const (
		project    = `"project":{"id":{"in":["p"]}}`
		unfinished = `{"state":{"type":{"nin":["completed","canceled",` +
			`"duplicate"]}}}`
		changed = `{"updatedAt":{"gte":"2026-01-02T03:04:05Z"}}`
	)
	for _, c := range []struct {
		since time.Time
		want  string
	}{
		{time.Time{}, `{` + project + `,` + strings.TrimPrefix(unfinished, "{")},
		{since, `{"or":[` + unfinished + `,` + changed +
			`,{"comments":{"some":` + changed + `}}],` + project + `}`},
	} {
		api, client := fake(t)
		api.RespondOnce(200, list("", last))
		_, err := client.OpenIssues(t.Context(), "a-key", []string{"p"}, c.since)
		requests := api.Take()
		if err != nil || len(requests) != 1 {
			t.Fatal(requests, err)
		}
		_, body, _ := strings.Cut(requests[0].String(), "\n{")
		if got := strings.Join(strings.Fields(body), ""); !strings.Contains(
			got, `"filter":`+c.want,
		) {
			t.Errorf("want the filter %s in {%s", c.want, got)
		}
	}
}

// TestLinkingIssues checks that each issue counts once, with its project.
func TestLinkingIssues(t *testing.T) {
	api, client := fake(t)
	const one = `{"issue":{"id":"a","project":{"id":"p","name":"n"}}}`
	api.RespondOnce(200, list(
		one+","+one+`,{"issue":{"id":"b","project":null}}`, last,
	))
	got, err := client.LinkingIssues(t.Context(), "a-key", "o/r")
	if err != nil || len(got) != 2 || got["a"] != (Project{"p", "n"}) ||
		got["b"] != (Project{}) {
		t.Errorf("LinkingIssues = %v, %v", got, err)
	}
	requests := api.Take()
	if !strings.Contains(requests[0].String(), `"//github.com/o/r/pull/"`) {
		t.Errorf("request: %v", requests[0])
	}
	_, err = client.LinkingIssues(t.Context(), "a-key", "o/r")
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("LinkingIssues of a failing Linear: %v", err)
	}
}

// TestIssue checks that an issue's lists and names are decoded, since all of an
// answer is stored, and when the issue got its status.
func TestIssue(t *testing.T) {
	api, client := fake(t)
	api.RespondOnce(200, list(`{"id":"1",
		"stateHistory":{"nodes":[{"startedAt":"2026-12-25T10:00:00Z"}]},
		"relations":{"nodes":[
			{"type":"blocks","relatedIssue":{"identifier":"SPA-2"}},
			{"type":"related","relatedIssue":{"identifier":"SPA-3"}}]},
		"inverseRelations":{"nodes":[
			{"type":"blocks","issue":{"identifier":"SPA-4"}},
			{"type":"duplicate","issue":{"identifier":"SPA-5"}}]},
		"attachments":{"nodes":[
			{"url":"https://github.com/o/r/pull/1"},
			{"url":"https://github.com/o/r/issues/2"},
			{"url":"https://example.com/o/r/pull/3"}]},
		"comments":{"nodes":[{"user":{"name":"Ada"}},
			{"user":null,"botActor":{"name":"bot"}},
			{"externalUser":{"name":"guest"}},{}]}}`, last))
	got, err := client.OpenIssues(
		t.Context(), "a-key", []string{"p"}, time.Time{},
	)
	if err != nil || len(got) != 1 {
		t.Fatalf("OpenIssues = %v, %v", got, err)
	}
	i := got[0]
	var holds []string
	for _, r := range i.Relations.Nodes {
		holds = append(holds, r.Type+" "+r.RelatedIssue.Identifier)
	}
	for _, r := range i.InverseRelations.Nodes {
		holds = append(holds, r.Type+" "+r.Issue.Identifier)
	}
	for _, a := range i.Attachments.Nodes {
		holds = append(holds, a.URL)
	}
	for _, c := range i.Comments.Nodes {
		holds = append(holds, c.User.Name+c.BotActor.Name+c.ExternalUser.Name)
	}
	want := []string{
		"blocks SPA-2", "related SPA-3", "blocks SPA-4", "duplicate SPA-5",
		"https://github.com/o/r/pull/1", "https://github.com/o/r/issues/2",
		"https://example.com/o/r/pull/3", "Ada", "bot", "guest", "",
	}
	if i.Since().Hour() != 10 || !(Issue{}).Since().IsZero() ||
		!slices.Equal(holds, want) {
		t.Errorf("issue: %+v, holds %q", i, holds)
	}
}
