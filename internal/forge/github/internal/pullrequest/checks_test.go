package pullrequest

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// attempt is one run (with a name) or status (with a context) on the head.
type attempt struct {
	run                         bool
	name                        string
	app, id                     int64
	status, conclusion, state   string
	started, completed, created time.Time
}

// headWith returns a pull request whose latest commit, its head, carries
// these attempts, as GitHub returns it.
func headWith(t *testing.T, attempts ...attempt) response.GitHubPullRequest {
	t.Helper()
	nodes := make([]map[string]any, 0, len(attempts))
	for _, a := range attempts {
		node := map[string]any{
			"status": a.status, "conclusion": a.conclusion, "state": a.state,
			"startedAt": a.started, "completedAt": a.completed,
			"createdAt": a.created, "databaseId": a.id,
		}
		if a.run {
			node["name"] = a.name
			node["checkSuite"] = map[string]any{
				"app": map[string]any{"databaseId": a.app},
			}
		} else {
			node["context"] = a.name
		}
		nodes = append(nodes, node)
	}
	text, err := json.Marshal(map[string]any{
		"headRefOid": "h",
		"commits": map[string]any{"nodes": []any{map[string]any{
			"commit": map[string]any{
				"oid": "h",
				"statusCheckRollup": map[string]any{
					"contexts": map[string]any{"nodes": nodes},
				},
			},
		}}},
	})
	var p response.GitHubPullRequest
	if err == nil {
		err = json.Unmarshal(text, &p)
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// outcomeOf returns how the one required check req stands on p.
func outcomeOf(
	t *testing.T, p response.GitHubPullRequest, req mainbranch.RequiredCheck,
) Result {
	t.Helper()
	results := Required(p, []mainbranch.RequiredCheck{req})
	if len(results) != 1 || results[0].Name != req.Name {
		t.Fatalf("results = %+v", results)
	}
	return results[0]
}

func TestRequiredInOrder(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	required := []mainbranch.RequiredCheck{
		{Name: "Lint", AppID: 15368},
		{Name: "Security", AppID: 15368},
		{Name: "Tests", AppID: 15368},
		{Name: "Protected files", AppID: 6324361},
		{Name: "AnyStatus"},
		{Name: "Absent"},
	}
	p := headWith(t,
		attempt{
			run: true, name: "Lint", app: 15368, status: "COMPLETED",
			conclusion: "SUCCESS", completed: t1,
		},
		attempt{
			run: true, name: "Security", app: 15368, status: "COMPLETED",
			conclusion: "SKIPPED", completed: t1,
		},
		attempt{
			run: true, name: "Tests", app: 15368, status: "COMPLETED",
			conclusion: "NEUTRAL", completed: t1,
		},
		attempt{
			run: true, name: "Protected files", app: 6324361,
			status: "COMPLETED", conclusion: "FAILURE", completed: t1,
		},
		attempt{name: "AnyStatus", state: "SUCCESS", created: t1},
		attempt{
			run: true, name: "UnrelatedCheck", app: 999,
			status: "COMPLETED", conclusion: "FAILURE", completed: t1,
		},
	)
	want := []Result{
		{Name: "Lint", Outcome: Passed},
		{Name: "Security", Outcome: Passed},
		{Name: "Tests", Outcome: Passed},
		{Name: "Protected files", Outcome: Failed},
		{Name: "AnyStatus", Outcome: Passed},
		{Name: "Absent", Outcome: Missing},
	}
	if got := Required(p, required); !slices.Equal(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := Required(p, nil); len(got) != 0 {
		t.Errorf("none required: %+v", got)
	}
}

func TestRequiredMatchesTheApp(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	lint := mainbranch.RequiredCheck{Name: "Lint", AppID: 15368}
	for name, a := range map[string]attempt{
		"a status for an app's check": {
			name: "Lint", state: "SUCCESS",
			created: t1,
		},
		"another app": {
			run: true, name: "Lint", app: 99999,
			status: "COMPLETED", conclusion: "SUCCESS", completed: t1,
		},
	} {
		if got := outcomeOf(t, headWith(t, a), lint); got.Outcome != Missing {
			t.Errorf("%s: %+v", name, got)
		}
	}
	protected := mainbranch.RequiredCheck{Name: "Protected files", AppID: 6324361}
	running := headWith(t, attempt{
		run: true, name: "Protected files",
		app: 6324361, status: "IN_PROGRESS", started: t1,
	})
	if got := outcomeOf(t, running, protected); got.Outcome != Running {
		t.Errorf("running: %+v", got)
	}
	cancelled := headWith(t, attempt{
		run: true, name: "Protected files",
		app: 6324361, status: "COMPLETED", conclusion: "CANCELLED",
		completed: t1,
	})
	if got := outcomeOf(t, cancelled, protected); got !=
		(Result{Name: "Protected files", Outcome: Finished, Text: "cancelled"}) {
		t.Errorf("cancelled: %+v", got)
	}
	statusFailed := headWith(t, attempt{
		name:  "Protected files",
		state: "FAILURE", created: t1,
	})
	if got := outcomeOf(t, statusFailed,
		mainbranch.RequiredCheck{Name: "Protected files"}); got.Outcome != Failed {
		t.Errorf("a failed status: %+v", got)
	}
}

func TestRequiredReruns(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	lint := mainbranch.RequiredCheck{Name: "Lint", AppID: 15368}
	build := mainbranch.RequiredCheck{Name: "ci/build"}
	run := func(conclusion string, finished time.Time, id int64) attempt {
		return attempt{
			run: true, name: "Lint", app: 15368, id: id,
			status: "COMPLETED", conclusion: conclusion, completed: finished,
		}
	}
	status := func(state string, at time.Time) attempt {
		return attempt{name: "ci/build", state: state, created: at}
	}
	for _, c := range []struct {
		name     string
		req      mainbranch.RequiredCheck
		attempts []attempt
		want     Result
	}{
		{
			"queued rerun", lint,
			[]attempt{
				run("SUCCESS", t1, 0),
				{run: true, name: "Lint", app: 15368, status: "QUEUED"},
			},
			Result{Outcome: Running},
		},
		{"pending status", build, []attempt{
			status("SUCCESS", t1),
			status("PENDING", t2),
		}, Result{Outcome: Running}},
		{"newer pass", lint, []attempt{
			run("FAILURE", t1, 0),
			run("SUCCESS", t2, 0),
		}, Result{Outcome: Passed}},
		{"newer fail", lint, []attempt{
			run("SUCCESS", t1, 0),
			run("FAILURE", t2, 0),
		}, Result{Outcome: Failed}},
		{"same time, by ID", lint, []attempt{
			run("FAILURE", t1, 100),
			run("SUCCESS", t1, 101),
		}, Result{Outcome: Passed}},
		{"same start, no ID", lint, []attempt{
			{
				run: true, name: "Lint", app: 15368, status: "COMPLETED",
				conclusion: "FAILURE", started: t1,
			},
			{
				run: true, name: "Lint", app: 15368, status: "COMPLETED",
				conclusion: "SUCCESS", started: t1,
			},
		}, Result{Outcome: Unclear, AllPassedOrFailed: true}},
		{"time and ID disagree", lint, []attempt{
			{
				run: true, name: "Lint", app: 15368, id: 200, status: "COMPLETED",
				conclusion: "FAILURE", created: t1,
			},
			{
				run: true, name: "Lint", app: 15368, id: 100, status: "COMPLETED",
				conclusion: "SUCCESS", created: t2,
			},
		}, Result{Outcome: Unclear, AllPassedOrFailed: true}},
		{
			"crossed, all passing", lint,
			[]attempt{
				run("SUCCESS", t1, 200),
				run("SUCCESS", t2, 100),
			},
			Result{Outcome: Unclear, AllPassed: true, AllPassedOrFailed: true},
		},
		{"crossed, one cancelled", lint, []attempt{
			run("CANCELLED", t1, 200),
			run("SUCCESS", t2, 100),
		}, Result{Outcome: Unclear}},
		{
			"no conclusion", lint,
			[]attempt{run("", t1, 0)},
			Result{Outcome: Finished, Text: "no conclusion"},
		},
		{
			"failed status", build,
			[]attempt{status("ERROR", t1)},
			Result{Outcome: Finished, Text: "error"},
		},
		{"newer passing status", build, []attempt{
			status("FAILURE", t1),
			status("SUCCESS", t2),
		}, Result{Outcome: Passed}},
		{
			"tied status", build,
			[]attempt{
				status("FAILURE", t1),
				status("SUCCESS", t1),
			},
			Result{Outcome: Unclear, AllPassedOrFailed: true},
		},
	} {
		c.want.Name = c.req.Name
		if got := outcomeOf(t, headWith(t, c.attempts...), c.req); got !=
			c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestRequiredOnlyOnTheHead checks that runs of another commit, or none at
// all, leave every required check missing.
func TestRequiredOnlyOnTheHead(t *testing.T) {
	lint := mainbranch.RequiredCheck{Name: "Lint"}
	stale := headWith(t, attempt{
		run: true, name: "Lint",
		status: "COMPLETED", conclusion: "SUCCESS",
	})
	stale.HeadRefOID = "newer"
	noRollup := headWith(t)
	noRollup.Commits.Nodes[0].Commit.StatusCheckRollup = nil
	noSHA := headWith(t, attempt{
		run: true, name: "Lint",
		status: "COMPLETED", conclusion: "SUCCESS",
	})
	noSHA.Commits.Nodes[0].Commit.OID = ""
	for name, p := range map[string]response.GitHubPullRequest{
		"another commit": stale, "no checks": noRollup,
		"a commit without its SHA": noSHA,
		"no commit":                {HeadRefOID: "h"},
	} {
		if got := outcomeOf(t, p, lint); got.Outcome != Missing {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// TestRequiredOnTheLatestCommit checks that only the latest of two commits
// counts, when it is the head.
func TestRequiredOnTheLatestCommit(t *testing.T) {
	commit := func(oid, conclusion string) map[string]any {
		return map[string]any{"commit": map[string]any{
			"oid": oid,
			"statusCheckRollup": map[string]any{"contexts": map[string]any{
				"nodes": []any{map[string]any{
					"name": "Lint", "status": "COMPLETED",
					"conclusion": conclusion,
				}},
			}},
		}}
	}
	for want, nodes := range map[Outcome][]any{
		Passed: {commit("old", "FAILURE"), commit("h", "SUCCESS")},
		Failed: {commit("old", "SUCCESS"), commit("h", "FAILURE")},
	} {
		text, err := json.Marshal(map[string]any{
			"headRefOid": "h", "commits": map[string]any{"nodes": nodes},
		})
		var p response.GitHubPullRequest
		if err == nil {
			err = json.Unmarshal(text, &p)
		}
		if err != nil {
			t.Fatal(err)
		}
		got := outcomeOf(t, p, mainbranch.RequiredCheck{Name: "Lint"})
		if got.Outcome != want {
			t.Errorf("want %s: %+v", want, got)
		}
	}
}
