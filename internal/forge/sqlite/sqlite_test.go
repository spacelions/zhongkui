package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

func opened(t *testing.T) store.Store {
	t.Helper()
	s := store.New(t.TempDir())
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func column(t *testing.T, s store.Store, query string) []string {
	t.Helper()
	var all []string
	err := s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return tables.DB(tx).NewRaw(query).Scan(ctx, &all)
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func raw(t *testing.T, s store.Store, statements ...string) {
	t.Helper()
	for _, stmt := range statements {
		if err := s.Keep(t.Context(), tables.Does(tables.Queries().NewRaw(stmt))); err != nil {
			t.Fatal(err)
		}
	}
}

func samplePullRequest() forge.PullRequest {
	day := func(d int) time.Time {
		return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC)
	}
	four, five := 4, 5
	return forge.PullRequest{
		RemoteID: "P1", Repository: "o/r", Number: 7, Title: "Title",
		URL: "https://p/7", Body: "Body", State: forge.PullRequestOpen,
		Draft: true, Author: "ann", Head: "head", Additions: 1, Deletions: 2,
		ChangedFiles: 3, CreatedAt: day(1), UpdatedAt: day(2),
		Origin: forge.OriginFork, Mergeable: forge.MergeableClean,
		Closure:  &forge.Closure{Who: "eve", At: day(10), URL: "https://ev"},
		CutShort: []forge.List{forge.ListComments},
		Comments: []forge.Comment{{
			ID: "C1", Author: "bob", Body: "Comment", Path: "a.go", Line: &four,
			URL: "https://c", CreatedAt: day(3),
		}},
		Reviews: []forge.Review{{
			ID: "R1", Author: "cy", State: forge.ReviewCommented, Body: "Review",
			URL: "https://r", SubmittedAt: day(4), Commit: "reviewed",
			Ours: true, Comments: []forge.Comment{{
				ID: "RC1", Author: "cy", Body: "Inline", Path: "b.go", Line: &five,
				URL: "https://i", CreatedAt: day(5),
			}},
		}},
		Commits: []forge.Commit{{
			SHA: "head", URL: "https://h", Headline: "Headline",
			CommittedAt: day(6), AuthorLogin: "ann", AuthorName: "Ann",
			Checks: []forge.Check{{
				ID: "K1", Name: "Tests", Kind: forge.CheckRun,
				Attempt: forge.AttemptPassed, Who: "ci", SourceID: 15, RunID: 9,
				StartedAt: day(7), CompletedAt: day(8), CreatedAt: day(7), URL: "https://t",
			}},
		}},
		MergeCommitChecks: []forge.Check{{
			ID: "MK1", Name: "Main", Kind: forge.CheckRun,
			Attempt: forge.AttemptPassed, Who: "ci", SourceID: 15, RunID: 11,
			StartedAt: day(7), CompletedAt: day(8), CreatedAt: day(7), URL: "https://m",
		}},
	}
}

func filled(t *testing.T, path string, vs ...reflect.Value) {
	t.Helper()
	var flat []reflect.Value
	for _, v := range vs {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				flat = append(flat, v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				flat = append(flat, v.Index(i))
			}
		default:
			flat = append(flat, v)
		}
	}
	if !slices.ContainsFunc(flat, func(v reflect.Value) bool {
		return !v.IsZero()
	}) {
		t.Errorf("%s is zero", path)
		return
	}
	if flat[0].Kind() != reflect.Struct ||
		flat[0].Type() == reflect.TypeFor[time.Time]() {
		return
	}
	typ := flat[0].Type()
	for i := range typ.NumField() {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		vals := make([]reflect.Value, len(flat))
		for j, v := range flat {
			vals[j] = v.Field(i)
		}
		filled(t, path+"."+f.Name, vals...)
	}
}

func TestKeepAndReadRoundTrip(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	st := New(s, "svc")
	open, seen, err := st.Known(ctx, []string{"o/r"})
	branches, branchErr := st.MainBranches(ctx)
	if err != nil || branchErr != nil || len(open) != 0 || seen != nil ||
		len(branches) != 0 {
		t.Fatalf("empty store: %v %v %v %v %v", open, seen, branches, err, branchErr)
	}
	wantMain := forge.MainBranch{
		SHA: "main", Settings: forge.SettingsPresent, SettingsText: "cfg",
		Rules:          forge.RulesKnown,
		RequiredChecks: []forge.RequiredCheck{{Name: "Tests", SourceID: 15}},
	}
	pr := samplePullRequest()
	gone := forge.PullRequest{
		RemoteID: "P2", Repository: "o/r", Number: 2, State: forge.PullRequestGone,
	}
	asked := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := st.KeepPoll(ctx, forge.PollSnapshot{
		PullRequests: []forge.PullRequest{pr, gone},
		Seen:         map[string]string{"P1": "m1"},
		Main:         map[string]forge.MainBranch{"O/R": wantMain, "o/s": {}},
	}, []forge.Change{{Item: "o/r#7", Kind: "comment", Text: "hello"}}, asked); err != nil {
		t.Fatal(err)
	}
	open, seen, err = st.Known(ctx, []string{"O/R"})
	if err != nil || len(open) != 1 || open[0].RemoteID != "P1" ||
		seen["P1"] != "m1" {
		t.Fatalf("Known: %+v %v %v", open, seen, err)
	}
	gotOpen, err := st.Open(ctx, []string{"O/R"})
	gotOne, found, oneErr := st.One(ctx, "O/R", 7)
	gotBranches, bErr := st.MainBranches(ctx)
	if err = errors.Join(err, oneErr, bErr); err != nil || !found ||
		len(gotOpen) != 1 || !reflect.DeepEqual(gotOpen[0], gotOne) ||
		!reflect.DeepEqual(gotBranches.Of("o/r"), wantMain) ||
		!gotBranches.Of("o/s").IsZero() {
		t.Fatalf("Open/One/MainBranches: %v %v %+v", found, err, gotBranches)
	}
	filled(t, "PullRequest", reflect.ValueOf(gotOpen[0]))
	filled(t, "MainBranch", reflect.ValueOf(gotBranches.Of("o/r")))
	if !reflect.DeepEqual(gotOpen[0], pr) {
		t.Fatalf("Open round trip mismatch:\ngot:  %+v\nwant: %+v", gotOpen[0], pr)
	}
	if _, found, err := st.One(ctx, "o/r", 99); err != nil || found {
		t.Fatalf("missing One: %v %v", found, err)
	}
	these, err := st.These(ctx, []forge.PullRequest{pr, gone})
	if err != nil || len(these) != 2 {
		t.Fatalf("These: %+v %v", these, err)
	}
	byNum := map[int]forge.PullRequest{}
	for _, p := range these {
		byNum[p.Number] = p
	}
	if !reflect.DeepEqual(byNum[pr.Number], pr) ||
		!reflect.DeepEqual(byNum[gone.Number], gone) {
		t.Fatalf("These round trip mismatch:\ngot:  %+v\nwant: %+v %+v", byNum, pr, gone)
	}
	if got, err := st.Open(ctx, nil); err != nil || got != nil {
		t.Fatalf("empty Open: %v %v", got, err)
	}
	if got, err := st.These(ctx, nil); err != nil || got != nil {
		t.Fatalf("empty These: %v %v", got, err)
	}
	if rows := column(t, s, `select closed from pull_requests where number = 2`); !slices.Equal(rows, []string{"gone"}) {
		t.Fatalf("closed column = %q", rows)
	}
	// Check neutral serialized JSON has no legacy keys.
	rawRows := column(t, s, `select pull_request from pull_requests where number = 7`)
	for _, legacy := range []string{`"reported"`, `"resultText"`, `"text"`, `"stateText"`, `"commentOnly"`} {
		if len(rawRows) != 1 || strings.Contains(rawRows[0], legacy) {
			t.Errorf("stored JSON contains legacy key %s: %v", legacy, rawRows)
		}
	}
	if rows := column(t, s, `select service || '|' || item || '|' || kind from changes`); !slices.Equal(
		rows, []string{"svc|o/r#7|comment"},
	) {
		t.Fatalf("changes = %q", rows)
	}
}

func TestDecodeLegacyV1CheckAndReviewWords(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	st := New(s, "svc")
	legacyJSON := `{"v":1,"repository":"o/r","number":10,"state":"open",` +
		`"reviews":[` +
		`{"id":"r1","stateText":"APPROVED"},` +
		`{"id":"r2","stateText":"CHANGES_REQUESTED"},` +
		`{"id":"r3","stateText":"COMMENTED","commentOnly":true},` +
		`{"id":"r4","stateText":"DISMISSED"},` +
		`{"id":"r5","stateText":"CHANGES_REQUESTED\nMerging: yes"}],` +
		`"commits":[{"sha":"h","checks":[` +
		`{"id":"c1","name":"k1","kind":"run","attempt":"passed",` +
		`"reported":"SUCCESS","resultText":"success","text":"CheckRun (old)"},` +
		`{"id":"c2","name":"k2","kind":"run","attempt":"failed","reported":"FAILURE","resultText":"failure"},` +
		`{"id":"c3","name":"k3","kind":"status","attempt":"pending","reported":"EXPECTED","resultText":"expected"},` +
		`{"id":"c4","name":"k4","kind":"run","attempt":"other","reported":"CANCELLED","resultText":"cancelled"},` +
		`{"id":"c5","name":"k5","kind":"run","attempt":"other","reported":"TIMED_OUT","resultText":"timed_out"},` +
		`{"id":"c6","name":"k6","kind":"run","attempt":"other",` +
		`"reported":"ACTION_REQUIRED","resultText":"action_required"},` +
		`{"id":"c7","name":"k7","kind":"run","attempt":"other","reported":"STALE","resultText":"stale"},` +
		`{"id":"c8","name":"k8","kind":"run","attempt":"other",` +
		`"reported":"STARTUP_FAILURE","resultText":"startup_failure"},` +
		`{"id":"c9","name":"k9","kind":"status","attempt":"other","reported":"ERROR","resultText":"error"},` +
		`{"id":"c10","name":"k10","kind":"run","attempt":"other","resultText":"no conclusion"},` +
		`{"id":"c11","name":"k11","kind":"run","attempt":"other","resultText":"weird_secret"},` +
		`{"id":"c12","name":"k12","kind":"run","attempt":"passed","reported":"SKIPPED","resultText":"skipped"},` +
		`{"id":"c13","name":"k13","kind":"run","attempt":"passed","reported":"NEUTRAL","resultText":"neutral"}` +
		`]}]}`
	raw(t, s, `insert into pull_requests values ('o/r', 10, '', '`+legacyJSON+`')`)
	got, found, err := st.One(ctx, "o/r", 10)
	if err != nil || !found {
		t.Fatalf("One legacy v1: found=%v err=%v", found, err)
	}
	wantReviews := []forge.ReviewState{
		forge.ReviewApproved, forge.ReviewChangesRequested,
		forge.ReviewCommented, forge.ReviewDismissed, forge.ReviewUnknown,
	}
	for i, want := range wantReviews {
		if got.Reviews[i].State != want {
			t.Errorf("review[%d].State = %q, want %q", i, got.Reviews[i].State, want)
		}
	}
	wantAttempts := []forge.AttemptResult{
		forge.AttemptPassed, forge.AttemptFailed, forge.AttemptPending,
		forge.AttemptCancelled, forge.AttemptTimedOut,
		forge.AttemptActionRequired, forge.AttemptStale,
		forge.AttemptStartupFailure, forge.AttemptError,
		forge.AttemptUnclear, forge.AttemptUnclear,
		forge.AttemptSkipped, forge.AttemptNeutral,
	}
	for i, want := range wantAttempts {
		if got.Commits[0].Checks[i].Attempt != want {
			t.Errorf("check[%d].Attempt = %q, want %q",
				i, got.Commits[0].Checks[i].Attempt, want)
		}
	}
	// Invalid neutral attempt or review state values are still rejected.
	for name, bad := range map[string]string{
		"bad attempt": `{"v":1,"repository":"o/r","number":11,"commits":[{"checks":[{"attempt":"SUCCESS"}]}]}`,
		"bad state":   `{"v":1,"repository":"o/r","number":11,"reviews":[{"state":"APPROVED"}]}`,
	} {
		raw(t, s, `delete from pull_requests`,
			`insert into pull_requests values ('o/r', 11, '', '`+bad+`')`)
		if _, err := st.Open(ctx, []string{"o/r"}); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestKeepNothingOnErrorAndRefuseZeroOrBlankService(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	st := New(s, "svc")
	good := forge.PullRequest{RemoteID: "P1", Repository: "o/r", Number: 1}
	bad := forge.PullRequest{
		RemoteID: "P2", Repository: "o/r", Number: 2,
		UpdatedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	err := st.KeepPoll(ctx, forge.PollSnapshot{
		PullRequests: []forge.PullRequest{good, bad},
		Seen:         map[string]string{"P1": "m1"},
	}, []forge.Change{{Item: "o/r#1", Kind: "comment"}}, time.Now())
	rows := column(t, s, `select count(*) from pull_requests
		union all select count(*) from changes
		union all select count(*) from forge_polls`)
	if err == nil || !slices.Equal(rows, []string{"0", "0", "0"}) {
		t.Fatalf("pre-tx write failure: rows=%v err=%v", rows, err)
	}
	if err := New(s, " ").KeepPoll(ctx, forge.PollSnapshot{}, nil, time.Now()); err == nil {
		t.Error("blank service allowed")
	}
	if err := st.KeepPoll(ctx, forge.PollSnapshot{
		PullRequests: []forge.PullRequest{{}},
	}, nil, time.Now()); !errors.Is(err, forge.ErrPullRequest) {
		t.Errorf("zero PullRequest err = %v", err)
	}
	if err := st.KeepPoll(ctx, forge.PollSnapshot{
		Main: map[string]forge.MainBranch{"o/r": {Settings: "bad"}},
	}, nil, time.Now()); !errors.Is(err, forge.ErrPullRequest) {
		t.Errorf("invalid MainBranch err = %v", err)
	}
	if err := st.KeepPoll(ctx, forge.PollSnapshot{
		Main: map[string]forge.MainBranch{"o/r\x00": {SHA: "abc"}},
	}, nil, time.Now()); !errors.Is(err, forge.ErrRepository) {
		t.Errorf("NUL MainBranch repository err = %v", err)
	}
}

func TestKeepPollAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	raw(t, s, `create trigger refuse_forge_polls before insert on forge_polls
		begin select raise(abort, 'refused'); end`)
	st := New(s, "svc")
	err := st.KeepPoll(ctx, forge.PollSnapshot{
		PullRequests: []forge.PullRequest{samplePullRequest()},
		Seen:         map[string]string{"P1": "m1"},
		Main:         map[string]forge.MainBranch{"o/r": {SHA: "main"}},
	}, []forge.Change{{Item: "o/r#7", Kind: "comment", Text: "hello"}}, time.Now())
	rows := column(t, s, `select count(*) from pull_requests
		union all select count(*) from changes
		union all select count(*) from forge_polls`)
	if err == nil || !slices.Equal(rows, []string{"0", "0", "0"}) {
		t.Fatalf("transaction rollback failed: rows=%v err=%v", rows, err)
	}
}

func TestSameRowsStay(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	st := New(s, "svc")
	repo, num, title, state := "o/r", 1, "one", forge.PullRequestOpen
	keep := func() int {
		t.Helper()
		pr := forge.PullRequest{
			RemoteID: "P1", Repository: repo, Number: num, Title: title, State: state,
		}
		if err := st.KeepPoll(ctx, forge.PollSnapshot{
			PullRequests: []forge.PullRequest{pr},
		}, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(column(t, s, "select total_changes()")[0])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := keep()
	var written []int
	for _, mut := range []func(){
		func() {},
		func() { state = forge.PullRequestMerged },
		func() { title = "two" },
		func() { repo = "O/R" },
	} {
		mut()
		after := keep()
		written = append(written, after-before)
		before = after
	}
	if want := []int{2, 3, 3, 3}; !slices.Equal(written, want) {
		t.Errorf("written = %v, want %v", written, want)
	}
}

func TestCorruptRowsNameFailingRecord(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	st := New(s, "svc")
	raw(t, s,
		`insert into pull_requests values ('o/r', 7, '', 'no JSON')`,
		`insert into forge_polls values ('seen', 'x'), ('main_branches', '{"o/r":"x"}')`,
	)
	target := forge.PullRequest{Repository: "o/r", Number: 7}
	_, _, knownErr := st.Known(ctx, []string{"o/r"})
	_, openErr := st.Open(ctx, []string{"o/r"})
	_, _, oneErr := st.One(ctx, "o/r", 7)
	_, theseErr := st.These(ctx, []forge.PullRequest{target})
	for name, err := range map[string]error{
		"Known": knownErr, "Open": openErr, "One": oneErr, "These": theseErr,
	} {
		if err == nil || !strings.Contains(err.Error(), "stored pull request o/r#7") {
			t.Errorf("%s err = %v", name, err)
		}
	}
	if _, err := st.MainBranches(ctx); err == nil ||
		!strings.Contains(err.Error(), `stored forge_polls row "main_branches"`) {
		t.Errorf("MainBranches err = %v", err)
	}
	raw(t, s, `delete from pull_requests`,
		`update forge_polls set value = '{"P1":"m1"}' where name = 'seen'`)
	if _, _, err := st.Known(ctx, []string{"o/r"}); err != nil {
		t.Errorf("valid json object for seen failed: %v", err)
	}
	raw(t, s, `update forge_polls set value = 'not json' where name = 'seen'`)
	if _, _, err := st.Known(ctx, []string{"o/r"}); err == nil ||
		!strings.Contains(err.Error(), `stored forge_polls row "seen"`) {
		t.Errorf("broken seen err = %v", err)
	}
	raw(t, s, `insert into pull_requests values ('o/r', 8, '', '{"v":99,"repository":"o/r","number":8}')`)
	if _, err := st.Open(ctx, []string{"o/r"}); err == nil ||
		!strings.Contains(err.Error(), "unsupported format 99") {
		t.Errorf("unsupported version err = %v", err)
	}
	raw(t, s, `delete from pull_requests`,
		`update forge_polls set value = '{"o/r":{"settings":"bad"}}' where name = 'main_branches'`)
	if _, err := st.MainBranches(ctx); err == nil ||
		!strings.Contains(err.Error(), `stored forge_polls row "main_branches"`) ||
		!strings.Contains(err.Error(), `main branch "o/r"`) {
		t.Errorf("invalid main branch err = %v", err)
	}
	raw(t, s, `update forge_polls set value = '{"o/r":{},"O/R":{}}' where name = 'main_branches'`)
	if _, err := st.MainBranches(ctx); err == nil ||
		!strings.Contains(err.Error(), `stored forge_polls row "main_branches"`) {
		t.Error("duplicate main branch repository allowed")
	}
	raw(t, s, `update forge_polls set value = '{"o/r":{"requiredChecks":[{"name":""}]}}' where name = 'main_branches'`)
	if _, err := st.MainBranches(ctx); err == nil {
		t.Error("invalid main branch required check allowed")
	}
	raw(t, s, `update forge_polls set value = '{}' where name = 'main_branches'`)
	for name, payload := range map[string]string{
		"bad comment": `{"v":1,"repository":"o/r","number":9,"comments":[{"line":0}]}`,
		"bad review":  `{"v":1,"repository":"o/r","number":9,"reviews":[{"comments":[{"line":0}]}]}`,
		"bad commit":  `{"v":1,"repository":"o/r","number":9,"commits":[{"checks":[{"kind":"bad"}]}]}`,
		"bad merge":   `{"v":1,"repository":"o/r","number":9,"mergeCommitChecks":[{"kind":"bad"}]}`,
		"bad repo":    `{"v":1,"repository":"","number":9}`,
	} {
		raw(t, s, `delete from pull_requests`,
			`insert into pull_requests values ('o/r', 9, '', '`+payload+`')`)
		if _, err := st.Open(ctx, []string{"o/r"}); err == nil {
			t.Errorf("%s: expected decode error", name)
		}
	}
	if _, err := st.These(ctx, []forge.PullRequest{}); err != nil {
		t.Errorf("empty These failed: %v", err)
	}
}

func TestBinaryCollatedTableUsesExplicitCollateNoCase(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s := store.New(home)
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	dbPath := filepath.Join(home, "Library", "Application Support", "zk", "zk.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// Rebuild pull_requests with binary collation to prove SQL explicitly sets
	// COLLATE NOCASE instead of relying on table DDL.
	for _, stmt := range []string{
		`drop table pull_requests`,
		`create table pull_requests (repository text, number integer, closed text not null, ` +
			`pull_request text not null, primary key (repository, number)) strict`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	st := New(s, "svc")
	pr := forge.PullRequest{
		RemoteID: "P1", Repository: "Owner/Repo", Number: 1, State: forge.PullRequestOpen,
	}
	if err := st.KeepPoll(ctx, forge.PollSnapshot{PullRequests: []forge.PullRequest{pr}}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	known, _, err := st.Known(ctx, []string{"owner/repo"})
	open, openErr := st.Open(ctx, []string{"owner/repo"})
	one, found, oneErr := st.One(ctx, "OWNER/REPO", 1)
	these, theseErr := st.These(ctx, []forge.PullRequest{{Repository: "owner/repo", Number: 1}})
	if err = errors.Join(err, openErr, oneErr, theseErr); err != nil ||
		len(known) != 1 || len(open) != 1 || !found || one.Number != 1 ||
		len(these) != 1 {
		t.Fatalf("COLLATE NOCASE failed: known=%d open=%d found=%v these=%d err=%v",
			len(known), len(open), found, len(these), err)
	}
}

func TestOddValuesAndNULRefusal(t *testing.T) {
	ctx := t.Context()
	const odd = `'?0 ?'); drop table pull_requests; --`
	s := opened(t)
	st := New(s, "svc")
	prs := []forge.PullRequest{
		{RemoteID: "1", Repository: "o/r" + odd, Number: 1, Title: odd + "\x00 after"},
		{RemoteID: "2", Repository: "o/s", Number: 1},
	}
	seen := map[string]string{odd + "\x00": odd + "\x00"}
	branches := map[string]forge.MainBranch{"o/r" + odd: {SHA: odd + "\x00"}}
	if err := st.KeepPoll(
		ctx, forge.PollSnapshot{PullRequests: prs, Seen: seen, Main: branches},
		nil, time.Now(),
	); err != nil {
		t.Fatal(err)
	}
	open, err := st.Open(ctx, []string{strings.ToUpper("o/r" + odd), "o/s"})
	one, found, oneErr := st.One(ctx, "o/r"+odd, 1)
	these, theseErr := st.These(ctx, prs)
	if err = errors.Join(err, oneErr, theseErr); err != nil || len(open) != 2 ||
		!found || one.Title != odd+"\x00 after" || len(these) != 2 {
		t.Fatalf("odd round trip failed: %v %v %v %v", len(open), found, len(these), err)
	}
	_, _, knownNUL := st.Known(ctx, []string{"o/r\x00"})
	_, openNUL := st.Open(ctx, []string{"o/r\x00"})
	_, _, oneNUL := st.One(ctx, "o/r\x00", 1)
	_, theseNUL := st.These(ctx, []forge.PullRequest{{Repository: "o/r\x00", Number: 1}})
	if !errors.Is(knownNUL, forge.ErrRepository) ||
		!errors.Is(openNUL, forge.ErrRepository) ||
		!errors.Is(oneNUL, forge.ErrRepository) ||
		!errors.Is(theseNUL, forge.ErrRepository) {
		t.Fatalf("NUL not refused: %v %v %v %v", knownNUL, openNUL, oneNUL, theseNUL)
	}
}

func TestCorruptMainBranchesAllowsOpenAndOneAndWrapsErrMainBranches(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	st := New(s, "svc")
	pr := samplePullRequest()
	if err := st.KeepPoll(ctx, forge.PollSnapshot{
		PullRequests: []forge.PullRequest{pr},
	}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{
		"bad json":       `{"o/r":"x"}`,
		"invalid domain": `{"o/r":{"settings":"bad"}}`,
	} {
		raw(t, s, `insert or replace into forge_polls values ('main_branches', '`+bad+`')`)
		gotOpen, openErr := st.Open(ctx, []string{"o/r"})
		gotOne, found, oneErr := st.One(ctx, "o/r", 7)
		if err := errors.Join(openErr, oneErr); err != nil ||
			len(gotOpen) != 1 || !found || !reflect.DeepEqual(gotOne, pr) {
			t.Fatalf("%s: Open/One failed: len=%d found=%v err=%v",
				name, len(gotOpen), found, err)
		}
		_, err := st.MainBranches(ctx)
		if !errors.Is(err, forge.ErrMainBranches) ||
			!strings.Contains(err.Error(), `stored forge_polls row "main_branches"`) {
			t.Errorf("%s: MainBranches err = %v, want forge.ErrMainBranches", name, err)
		}
	}
	// A non-payload DB error must not wrap forge.ErrMainBranches.
	raw(t, s, `drop table forge_polls`)
	_, dbErr := st.MainBranches(ctx)
	if dbErr == nil || errors.Is(dbErr, forge.ErrMainBranches) {
		t.Errorf("dropped table err = %v, want non-ErrMainBranches DB error", dbErr)
	}
}
