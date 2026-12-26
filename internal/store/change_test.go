package store

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// rowsOf returns each change of item of service, as an opened card reads them.
const rowsOf = `select id || '|' || kind || '|' || old_value || '|' ||
	new_value || '|' || who || '|' || through_program || '|' || happened ||
	'|' || noticed || '|' || link from changes
	where service = ? and item = ? order by id`

// changesOf returns the rows of item of service.
func changesOf(t *testing.T, s Store, service, item string) []string {
	t.Helper()
	var texts []string
	rows, err := s.db.DB.QueryContext(t.Context(), rowsOf, service, item)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		texts = append(texts, text)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return texts
}

// TestChanges checks that the changes of one item come in order and by the
// index, that items whose keys differ only in capitals stay apart, and that a
// change of a service that zk does not know is kept like any other.
func TestChanges(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	at := time.Date(2026, 12, 26, 9, 30, 0, 0, time.FixedZone("x", 3600))
	change := func(service, item, kind string) Change {
		return Change{Service: service, Item: item, Kind: kind, Noticed: at}
	}
	full := Change{
		Service: Linear, Item: "a", Kind: "status", Old: "Todo", New: "Done",
		Who: "Ada", ThroughProgram: true, Happened: at, Noticed: at,
		Link: "https://linear.app/x",
	}
	err := s.KeepLook(ctx, Linear, Look{}, ChangeAnswer([]Change{
		full,
		change(Linear, "A", "title"),
		change("gitlab", "group/project!12", "merged"),
	}))
	if err == nil {
		err = s.KeepLook(ctx, Linear, Look{},
			ChangeAnswer([]Change{change(Linear, "a", "comment")}),
			ChangeAnswer(nil))
	}
	if err != nil {
		t.Fatal(err)
	}
	for item, want := range map[[2]string][]string{
		{Linear, "a"}: {
			"1|status|Todo|Done|Ada|1|2026-12-26T08:30:00Z|" +
				"2026-12-26T08:30:00Z|https://linear.app/x",
			"4|comment||||0||2026-12-26T08:30:00Z|",
		},
		{Linear, "A"}: {"2|title||||0||2026-12-26T08:30:00Z|"},
		{"gitlab", "group/project!12"}: {
			"3|merged||||0||2026-12-26T08:30:00Z|",
		},
	} {
		got := changesOf(t, s, item[0], item[1])
		if !slices.Equal(got, want) {
			t.Errorf("%v: %q, want %q", item, got, want)
		}
	}
	var id, parent, unused int
	var detail string
	err = s.db.DB.QueryRowContext(ctx, "explain query plan "+rowsOf,
		Linear, "a").Scan(&id, &parent, &unused, &detail)
	if err != nil || !strings.Contains(detail, "USING INDEX changes_item") ||
		strings.Contains(detail, "TEMP B-TREE") {
		t.Error("the plan:", detail, err)
	}
}

// TestChangesTogether checks that changes and the look that they come with are
// written together or not at all.
func TestChangesTogether(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	err := s.KeepLook(ctx, Linear, Look{Failure: "written"},
		ChangeAnswer([]Change{{Service: Linear, Item: "a", Kind: "title"}}),
		ChangeAnswer([]Change{{Service: Linear, Kind: "title"}}))
	state, readErr := ReadState(ctx, s)
	if err == nil || readErr != nil || state.Linear.Failure != "" ||
		len(changesOf(t, s, Linear, "a")) != 0 {
		t.Error("written in part:", err, readErr, state.Linear)
	}
}

// TestFirstLines checks that what is kept of a long text is its first two lines
// with something in them, cut at 200 characters, not bytes.
func TestFirstLines(t *testing.T) {
	long := strings.Repeat("中", 199)
	for text, want := range map[string]string{
		"":                       "",
		"\n \r\n":                "",
		"one":                    "one",
		"\r\n one \r\n\r\ntwo\n": "one\ntwo",
		"one\ntwo\nthree":        "one\ntwo",
		long + "文字":              long + "文",
	} {
		if got := firstLines(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// TestLongText checks that of a long text its first lines are kept in the new
// value, after what else it has, and that the other values are kept whole.
func TestLongText(t *testing.T) {
	s := opened(t, t.TempDir())
	const text = "\n one\n\ntwo\nthree"
	whole := strings.Repeat("a", 201) + "\nb\nc"
	err := s.KeepLook(t.Context(), GitHub, Look{}, ChangeAnswer([]Change{
		{
			Service: GitHub, Item: "i", Kind: "review", New: "COMMENTED",
			Text: text,
		},
		{
			Service: GitHub, Item: "i", Kind: "review", New: "APPROVED",
			Text: "\n \n",
		},
		{Service: GitHub, Item: "i", Kind: "comment", Text: text},
		{Service: GitHub, Item: "i", Kind: "title", Old: whole, New: whole},
	}))
	got := column(t, s.db, `select old_value || '|' || new_value from changes
		order by id`)
	want := []string{
		"|COMMENTED: one\ntwo", "|APPROVED", "|one\ntwo", whole + "|" + whole,
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%q, %v", got, err)
	}
}

// TestReadBack checks which stored issues and pull requests are read: those
// asked for, open or not, whatever the case of a repository's name, and none
// without asking the database.
func TestReadBack(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	kept := func(title string) answer { return answer{Title: title} }
	err := s.KeepLook(ctx, Linear, Look{},
		IssueAnswer([]Issue{
			{ID: "a", Answer: kept("a")},
			{ID: "b", Closed: "finished", Answer: kept("b")},
			{ID: "c", Answer: kept("c")},
		}),
		PullRequestAnswer([]PullRequest{
			{Repository: "o/r", Number: 1, Answer: kept("r1")},
			{Repository: "o/r", Number: 2, Closed: "merged", Answer: kept("r2")},
			{Repository: "o/s", Number: 1, Answer: kept("s1")},
			{Repository: "o/s", Number: 2, Answer: kept("s2")},
		}))
	if err != nil {
		t.Fatal(err)
	}
	titles := func(all []answer) []string {
		var titles []string
		for _, a := range all {
			titles = append(titles, a.Title)
		}
		slices.Sort(titles)
		return titles
	}
	issues, err := ReadIssues[answer](ctx, s, []string{"a", "b", "none"})
	if err != nil || !slices.Equal(titles(issues), []string{"a", "b"}) {
		t.Error("ReadIssues:", issues, err)
	}
	pulls, err := ReadPullRequests[answer](ctx, s, []PullRequest{
		{Repository: "O/R", Number: 2},
		{Repository: "o/s", Number: 1},
		{Repository: "o/r", Number: 9},
	})
	if err != nil || !slices.Equal(titles(pulls), []string{"r2", "s1"}) {
		t.Error("ReadPullRequests:", pulls, err)
	}
	// A closed database fails each read that asks it.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	issues, err = ReadIssues[answer](ctx, s, nil)
	pulls, pullsErr := ReadPullRequests[answer](ctx, s, nil)
	if issues != nil || pulls != nil || err != nil || pullsErr != nil {
		t.Error("with none:", issues, pulls, err, pullsErr)
	}
	_, err = ReadIssues[answer](ctx, s, []string{"a"})
	_, pullsErr = ReadPullRequests[answer](ctx, s,
		[]PullRequest{{Repository: "o/r", Number: 1}})
	if err == nil || pullsErr == nil {
		t.Error("read a closed database")
	}
}
