package pullrequest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spacelions/zhongkui/internal/ai"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/workflow"
)

const lifecycleConfig = `[protected]
documents = ["AGENTS.md"]

[roles.coding]
vendor = "claude"
model = "sonnet"

[roles.acceptance]
vendor = "gemini"
model = "gemini-4-neon-xhigh"
`

type fakeVendor struct {
	name       string
	program    string
	findErr    error
	renderErr  error
	onFind     func()
	onRender   func()
	readOutput func(outputDir string) (ai.Output, error)
}

var _ ai.Vendor = fakeVendor{}

func (f fakeVendor) Name() string { return f.name }

func (f fakeVendor) FindProgram() (string, error) {
	if f.onFind != nil {
		f.onFind()
	}
	if f.findErr != nil {
		return "", f.findErr
	}
	return f.program, nil
}

func (f fakeVendor) ConversationOutputRoot(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".fake-ai", "brain")
}

func (f fakeVendor) RenderHook(cfg ai.HookConfig) ([]byte, error) {
	if f.onRender != nil {
		f.onRender()
	}
	if f.renderErr != nil {
		return nil, f.renderErr
	}
	if !ai.ValidAbsPath(cfg.ZKPath) || !ai.ValidAbsPath(cfg.PolicyPath) {
		return nil, errors.New("zk and policy paths must be valid absolute paths")
	}
	return []byte("#!/bin/sh\n"), nil
}

func (f fakeVendor) RenderHooksConfig(
	hookPath string,
) (hooksJSON, settingsJSON []byte, err error) {
	if !ai.ValidAbsPath(hookPath) {
		return nil, nil, errors.New("hook path must be a valid absolute path")
	}
	return []byte(`{}`), []byte(`{}`), nil
}

func (fakeVendor) DecodeHookRequest([]byte) (ai.HookRequest, error) {
	return ai.HookRequest{}, errors.New("unused in pullrequest unit tests")
}

func (fakeVendor) BuildHookResponse(
	ai.HookRequest, ai.ResponseSpec,
) ([]byte, error) {
	return nil, errors.New("unused in pullrequest unit tests")
}

func (fakeVendor) ValidateInvocation(inv ai.Invocation) error {
	if !ai.ValidAbsPath(inv.Program) || strings.TrimSpace(inv.Model) == "" {
		return errors.New("invalid invocation")
	}
	return nil
}

func (f fakeVendor) Start(
	ctx context.Context, inv ai.Invocation, runID, outputDir string,
) (*ai.PendingSession, error) {
	if err := f.ValidateInvocation(inv); err != nil {
		return nil, err
	}
	return ai.StartSession(ctx, ai.SessionSpec{
		RunID: runID, Program: inv.Program, Dir: inv.Workspace,
		OutputDir: outputDir,
		Env:       []string{"HOME=" + inv.Home, "PATH=/usr/bin:/bin"},
	})
}

func (f fakeVendor) ReadOutput(outputDir string) (ai.Output, error) {
	if f.readOutput != nil {
		return f.readOutput(outputDir)
	}
	raw, err := ai.ReadPrivateFile(outputDir, ai.OutFile, ai.MaxOutputBytes)
	if err != nil {
		return ai.Output{}, err
	}
	var out ai.Output
	if err := json.Unmarshal(raw, &out); err != nil {
		return ai.Output{}, err
	}
	return out, nil
}

func testVendors(program string) runner.Vendors {
	return runner.NewVendors(fakeVendor{name: "gemini", program: program})
}

func writeFakeProgram(t *testing.T, name, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

type lifecycleRepo struct {
	mainSHA, blobID, head1, head2, hookPath string
}

func setupLifecycleRepo(t *testing.T, cfgText string) lifecycleRepo {
	t.Helper()
	testutil.ClearRepoEnv(t)
	t.Setenv("GIT_AUTHOR_NAME", "zk test")
	t.Setenv("GIT_AUTHOR_EMAIL", "zk@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "zk test")
	t.Setenv("GIT_COMMITTER_EMAIL", "zk@example.invalid")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	work := t.TempDir()
	src := filepath.Join(work, "src")
	remotes := filepath.Join(work, "remotes")
	bare := filepath.Join(remotes, "o", "r.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit(work, "init", "-q", "-b", "main", src)
	for rel, body := range map[string]string{
		"a.go":                  "package a\n",
		"AGENTS.md":             "# Rules\n",
		".zhongkui/config.toml": cfgText,
		"docs/workflow/inc.md":  "Included checklist.\n",
		"docs/workflow/5a-review-a-pull-request.md": "Header\n---\n" +
			"[Include: list](inc.md)\nReview {PR} r{ROUND} ({REVIEWER}).\n",
		"docs/workflow/5b-review-the-security.md": "Header\n---\n" +
			"Security {PR} r{ROUND} ({REVIEWER}).\n",
	} {
		dst := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGit(src, "add", ".")
	runGit(src, "commit", "-q", "-m", "main")
	mainSHA := runGit(src, "rev-parse", "HEAD")
	blobID := runGit(src, "rev-parse", mainSHA+":.zhongkui/config.toml")

	mkBranch := func(name, file, body string) string {
		t.Helper()
		runGit(src, "checkout", "-q", "main")
		runGit(src, "checkout", "-q", "-b", name)
		if err := os.WriteFile(
			filepath.Join(src, file), []byte(body), 0o600,
		); err != nil {
			t.Fatal(err)
		}
		runGit(src, "add", ".")
		runGit(src, "commit", "-q", "-m", name)
		return runGit(src, "rev-parse", "HEAD")
	}
	head1 := mkBranch("b1", "a.go", "package a // one\n")
	head2 := mkBranch("b2", "b.go", "package a // two\n")
	runGit(src, "checkout", "-q", "main")
	runGit(work, "clone", "-q", "--bare", src, bare)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	hookPath := filepath.Join(work, "git.hook")
	script := "#!/bin/sh\n" +
		`root="` + remotes + `"` + "\n" +
		`real="` + realGit + `"` + "\n" +
		`hook="` + hookPath + `"` + "\n" +
		`[ -f "$hook" ] && . "$hook"` + "\n" +
		`first=1` + "\n" +
		`for arg in "$@"; do` + "\n" +
		`  if [ "$first" = 1 ]; then set --; first=0; fi` + "\n" +
		`  case "$arg" in` + "\n" +
		`  https://github.com/*) arg="$root/${arg#https://github.com/}" ;;` +
		"\n" +
		`  esac` + "\n" +
		`  set -- "$@" "$arg"` + "\n" +
		`done` + "\n" +
		`exec "$real" "$@"` + "\n"
	testutil.FakeProgram(t, "git", script)
	return lifecycleRepo{mainSHA, blobID, head1, head2, hookPath}
}

type lifecycleSeed struct {
	mainSHA, blobID, cfgText string
	issues                   []linear.Issue
	closedIssues             map[string]string
	pulls                    []github.PullRequest
}

func seedLifecycleStore(t *testing.T, s store.Store, in lifecycleSeed) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Round(0)
	followed := []store.Followed{{Repository: "o/r", Project: "p1", Name: "one"}}
	rawMain, err := json.Marshal(github.RepositoryMain{
		SHA:            in.mainSHA,
		SettingsStatus: github.SettingsPresent,
		SettingsText:   in.cfgText,
		SettingsBlobID: in.blobID,
		RulesStatus:    github.RulesKnown,
		RequiredChecks: []github.RequiredCheck{{Name: "Lint", AppID: 15}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]store.PullRequest, 0, len(in.pulls))
	for _, p := range in.pulls {
		rows = append(rows, store.PullRequest{
			Repository: p.Repository.NameWithOwner, Number: p.Number, Answer: p,
		})
	}
	issueRows := make([]store.Issue, 0, len(in.issues))
	for _, i := range in.issues {
		issueRows = append(issueRows, store.Issue{
			ID: i.ID, Identifier: i.Identifier, Project: "p1",
			Closed: in.closedIssues[i.ID], Answer: i,
		})
	}
	err = errors.Join(
		s.Started(ctx, store.Service{PID: 1, Version: "v1", Started: now}),
		s.Follow(ctx, "o/r", followed),
		s.KeepLook(ctx, store.Linear, store.Look{
			Service: now, Following: followed, Asked: now, Answered: now,
		}, store.IssueAnswer(issueRows)),
		s.KeepLook(ctx, store.GitHub, store.Look{
			Service: now, Following: followed, Asked: now, Answered: now,
			Main: map[string]json.RawMessage{"o/r": rawMain},
		}, store.PullRequestAnswer(rows)),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func validResultJSON() string {
	return `{"form":"zk review","version":1,"verdict":"nothing must change",` +
		`"must_change":[],"earlier":[],` +
		`"criteria":[{"criterion":"AC1","state":"proved","why":"tested"}],` +
		`"security_review":{"needed":"no","why":"clean"},` +
		`"text":"**Round 1 review (Gemini)**\n**Nothing must change**\n\nNone"}`
}

func validResultNoCriteriaJSON() string {
	return `{"form":"zk review","version":1,"verdict":"nothing must change",` +
		`"must_change":[],"earlier":[],"criteria":[],` +
		`"security_review":{"needed":"no","why":"clean"},` +
		`"text":"**Round 1 review (Gemini)**\n**Nothing must change**\n\nNone"}`
}

func insertRunningRow(t *testing.T, s store.Store, run store.Run) {
	t.Helper()
	ok, err := store.ReserveRun[linear.Issue, github.PullRequest](
		t.Context(), s,
		func(store.Snapshot[linear.Issue, github.PullRequest]) (
			store.Run, bool, error,
		) {
			return run, true, nil
		},
	)
	if err != nil || !ok {
		t.Fatalf("insertRunningRow: ok=%v err=%v", ok, err)
	}
	if run.PID > 0 {
		if err := s.RecordRunProcess(t.Context(), run.ID, store.ProcessIdentity{
			PID: run.PID, SessionID: run.SessionID, ProcStart: run.ProcStart,
			StartedAt: run.StartedAt, DeadlineAt: run.DeadlineAt,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

type endedArtifacts struct {
	runID, runDir, outDir, resultJSON string
	exitCode                          int
	endedAt                           time.Time
}

func writeEndedArtifacts(t *testing.T, a endedArtifacts) {
	t.Helper()
	for _, d := range []string{
		a.runDir, filepath.Join(a.runDir, "checkout"),
		filepath.Join(a.runDir, "tmp"), a.outDir,
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rawEnd, err := json.Marshal(ai.EndedRecord{
		RunID: a.runID, ExitCode: a.exitCode, EndedAt: a.endedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	gateBytes, err := json.Marshal(runner.GatePolicy{
		RunID: a.runID, Vendor: "gemini",
		CheckoutDir: filepath.Join(a.runDir, "checkout"),
		MaterialDir: filepath.Join(a.runDir, "material"),
		TryScript:   filepath.Join(a.runDir, "try.sh"),
		ResultFile:  filepath.Join(a.runDir, "result.json"),
		Form: form.Spec{
			Form: form.Review, Version: form.Version,
			Reviewer: "Gemini", Round: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for dst, body := range map[string]string{
		filepath.Join(a.outDir, ai.EndedFile): string(rawEnd),
		filepath.Join(a.outDir, ai.OutFile): `{"conversation_id":"conv-1",` +
			`"status":"SUCCESS","response":"done"}`,
		filepath.Join(a.runDir, "gate.json"):   string(gateBytes),
		filepath.Join(a.runDir, "result.json"): a.resultJSON,
	} {
		if err := os.WriteFile(dst, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLifecyclePrepareLaunchAndSettle(t *testing.T) {
	repo := setupLifecycleRepo(t, lifecycleConfig)
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)
	agentsMarker := filepath.Join(t.TempDir(), "saw-agents")
	aiProg := writeFakeProgram(t, "fake-ai", "#!/bin/sh\n"+
		`run_dir=$(cd .. && pwd)`+"\n"+
		`if [ -f "$run_dir/material/AGENTS.md" ]; then : > "`+agentsMarker+`"; fi`+
		"\n"+
		`if grep -q '"AC1"' "$run_dir/gate.json"; then`+"\n"+
		`  printf '%s' '`+validResultJSON()+`' > "$run_dir/result.json"`+"\n"+
		`else`+"\n"+
		`  printf '%s' '`+validResultNoCriteriaJSON()+`' > "$run_dir/result.json"`+
		"\n"+
		`fi`+"\n"+
		`printf '{"conversation_id":"conv-live","status":"SUCCESS",`+
		`"response":"ok"}\n'`+"\n")
	fakeZK := writeFakeProgram(t, "zk", "#!/bin/sh\n")

	// Pull request #1 links a CLOSED/DONE Linear issue, and younger #2 has
	// [SPA-0]: both MUST start and settle to posting without livelock.
	home := t.TempDir()
	s := openTestStore(t, home)
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	pull1 := makePullRequest(
		t, 1, "feat[SPA-10]: closed issue", repo.head1, t1, false,
	)
	pull2 := makePullRequest(
		t, 2, "feat[SPA-0]: younger", repo.head2, t1.Add(time.Minute), false,
	)
	iss := linear.Issue{
		ID: "i1", Identifier: "SPA-10", Title: "Full flow",
		Description: "## Acceptance criteria\n\n- **AC1:** works.\n",
	}
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: repo.mainSHA, blobID: repo.blobID, cfgText: lifecycleConfig,
		issues:       []linear.Issue{iss},
		closedIssues: map[string]string{"i1": "done"},
		pulls:        []github.PullRequest{pull1, pull2},
	})

	var logBuf bytes.Buffer
	wake := make(chan struct{}, 1)
	w := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK, Vendors: testVendors(aiProg),
		Log: slog.New(slog.NewTextHandler(&logBuf, nil)), Wake: wake,
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	deadline := time.Now().Add(15 * time.Second)
	var runs1, runs2 []store.Run
	for time.Now().Before(deadline) {
		var err1, err2 error
		runs1, err1 = store.ReadRuns(t.Context(), s, "o/r", 1)
		runs2, err2 = store.ReadRuns(t.Context(), s, "o/r", 2)
		if err1 == nil && err2 == nil &&
			len(runs1) == 1 && runs1[0].State == store.RunPosting &&
			len(runs2) == 1 && runs2[0].State == store.RunPosting {
			break
		}
		<-time.After(15 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v\nlog:\n%s", err, logBuf.String())
	}
	if len(runs1) != 1 || runs1[0].State != store.RunPosting ||
		runs1[0].Verdict != "nothing must change" ||
		runs1[0].Conversation != "conv-live" ||
		!strings.Contains(runs1[0].ResultJSON, "AC1") ||
		len(runs2) != 1 || runs2[0].State != store.RunPosting {
		st, _ := store.ReadState(t.Context(), s)
		t.Fatalf("settled runs = %+v / %+v\nreviews = %+v\nlog:\n%s",
			runs1, runs2, st.Reviews, logBuf.String())
	}
	if _, err := os.Stat(agentsMarker); err != nil {
		t.Errorf("pinned main AGENTS.md was not written to material/: %v", err)
	}
	// Run cache cleaned; private logs preserved.
	runDir := filepath.Dir(runs1[0].WorktreePath)
	if _, err := os.Lstat(runDir); !os.IsNotExist(err) {
		t.Errorf("run cache not cleaned: %v", err)
	}
	outPath := filepath.Join(runs1[0].OutputPath, ai.OutFile)
	if _, err := os.Stat(outPath); err != nil {
		t.Errorf("private out.json missing: %v", err)
	}
}

func TestLifecyclePrepareErrorsAndReserveConflicts(t *testing.T) {
	repo := setupLifecycleRepo(t, lifecycleConfig)
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)
	fakeZK := writeFakeProgram(t, "zk", "#!/bin/sh\n")
	aiProg := writeFakeProgram(t, "fake-ai", "#!/bin/sh\n")

	home := t.TempDir()
	s := openTestStore(t, home)
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	pull := makePullRequest(t, 1, "feat[SPA-0]: prep", repo.head1, t1, false)
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: repo.mainSHA, blobID: repo.blobID, cfgText: lifecycleConfig,
		pulls: []github.PullRequest{pull},
	})

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	alloc := Allocation{
		Kind: AllocateStart, Repository: "o/r", Number: 1, Key: "o/r#1",
		Role: assemblepullrequest.StepReview, Round: 1,
		Input:  assemblepullrequest.Input{Head: repo.head1},
		Vendor: "gemini", Model: "gemini-4-neon-xhigh",
		Path: assemblepullrequest.ScopeFull,
	}

	// Missing vendor program fails prepareRun cleanly.
	wMissing := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK,
		Vendors: runner.NewVendors(fakeVendor{
			name: "gemini", findErr: errors.New("ai tool missing"),
		}),
		Log: log, Wake: make(chan struct{}, 1),
	})
	if _, prepErr, dbErr := wMissing.prepareRun(
		t.Context(), alloc,
	); dbErr != nil || prepErr == nil {
		t.Fatalf("missing vendor: prepErr=%v dbErr=%v", prepErr, dbErr)
	}

	w := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK, Vendors: testVendors(aiProg),
		Log: log, Wake: make(chan struct{}, 1),
	})

	// verifySnapMain error cases: missing pull request, bad JSON, missing blob.
	if _, _, err := verifySnapMain(
		store.PullRequestSnapshot[linear.Issue, github.PullRequest]{}, "o/r",
	); err == nil {
		t.Error("verifySnapMain missing pull succeeded")
	}
	badJSONSnap := store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
		Found: true,
		State: store.State{
			GitHub: store.Look{Main: map[string]json.RawMessage{
				"o/r": json.RawMessage(`"bad"`),
			}},
		},
	}
	if _, _, err := verifySnapMain(badJSONSnap, "o/r"); err == nil {
		t.Error("verifySnapMain bad JSON succeeded")
	}
	noBlobSnap := store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
		Found: true,
		State: store.State{
			GitHub: store.Look{Main: map[string]json.RawMessage{
				"o/r": json.RawMessage(`{"sha":"abc"}`),
			}},
		},
	}
	if _, _, err := verifySnapMain(noBlobSnap, "o/r"); err == nil {
		t.Error("verifySnapMain missing blob succeeded")
	}

	// fetchPinnedRepo error cases: open error, fetch error, mismatched blob.
	if _, _, _, _, err := fetchPinnedRepo(
		t.Context(), "/dev/null/impossible", "o/r",
		github.RepositoryMain{SHA: repo.mainSHA, SettingsBlobID: repo.blobID},
		repo.head1,
	); err == nil {
		t.Error("fetchPinnedRepo bad root succeeded")
	}
	if _, _, _, _, err := fetchPinnedRepo(
		t.Context(), filepath.Join(home, "Library", "Caches", "zk", "repositories"),
		"o/r",
		github.RepositoryMain{SHA: repo.mainSHA, SettingsBlobID: repo.blobID},
		strings.Repeat("f", 40),
	); err == nil {
		t.Error("fetchPinnedRepo bad head succeeded")
	}
	if _, _, _, _, err := fetchPinnedRepo(
		t.Context(), filepath.Join(home, "Library", "Caches", "zk", "repositories"),
		"o/r",
		github.RepositoryMain{SHA: repo.mainSHA, SettingsBlobID: "wrong-blob"},
		repo.head1,
	); err == nil {
		t.Error("fetchPinnedRepo mismatched blob succeeded")
	}

	// prepareRun error paths: missing pull hits verifySnapMain, relative home
	// (with valid diffs root) hits SetupWorkspace, bad role hits
	// buildPreparedEnv (and cleans up).
	missingAlloc := alloc
	missingAlloc.Number = 99
	if _, prepErr, dbErr := w.prepareRun(
		t.Context(), missingAlloc,
	); dbErr != nil || prepErr == nil {
		t.Fatalf("missing pull prepareRun: prepErr=%v dbErr=%v", prepErr, dbErr)
	}
	wRel := NewWorker(Options{
		Store: s, Home: "rel-home", Program: fakeZK,
		Vendors: testVendors(aiProg), Log: log, Wake: make(chan struct{}, 1),
	})
	wRel.diffs = w.diffs
	if _, prepErr, dbErr := wRel.prepareRun(t.Context(), alloc); dbErr != nil ||
		prepErr == nil {
		t.Fatalf("rel home: prepErr=%v dbErr=%v", prepErr, dbErr)
	}
	badRole := alloc
	badRole.Role = "unknown"
	if _, prepErr, dbErr := w.prepareRun(t.Context(), badRole); dbErr != nil ||
		prepErr == nil {
		t.Fatalf("bad role: prepErr=%v dbErr=%v", prepErr, dbErr)
	}

	// buildPreparedEnv errors: AddWorktree failure, failing AGENTS.md read, and
	// WriteMaterialFiles failure.
	prep, prepErr, dbErr := w.prepareRun(t.Context(), alloc)
	if prepErr != nil || dbErr != nil {
		t.Fatalf("valid prepareRun: prepErr=%v dbErr=%v", prepErr, dbErr)
	}
	w.discardRunCache(t.Context(), "o/r", prep.paths)

	cp, pinnedMain, comp, patch, err := fetchPinnedRepo(
		t.Context(), w.diffs.root, "o/r",
		github.RepositoryMain{SHA: repo.mainSHA, SettingsBlobID: repo.blobID},
		repo.head1,
	)
	if err != nil {
		t.Fatal(err)
	}
	badWTPaths, err := runner.SetupWorkspace(home, "run-badwt")
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(badWTPaths.CheckoutDir, []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.buildPreparedEnv(t.Context(), prepEnv{
		vendorBin: aiProg, runID: "run-badwt", paths: badWTPaths,
		alloc: alloc, cp: cp, pinnedMain: pinnedMain, comp: comp, patch: patch,
	}); err == nil {
		t.Error("buildPreparedEnv with file at checkout succeeded")
	}
	w.discardRunCache(t.Context(), "o/r", badWTPaths)

	badAgentsPaths, err := runner.SetupWorkspace(home, "run-badagents")
	if err != nil {
		t.Fatal(err)
	}
	origGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testutil.FakeProgram(t, "git", "#!/bin/sh\n"+
		`case "$*" in *cat-file*AGENTS.md*) exit 2 ;; esac`+"\n"+
		`exec "`+origGit+`" "$@"`+"\n")
	if _, err := w.buildPreparedEnv(t.Context(), prepEnv{
		vendorBin: aiProg, runID: "run-badagents", paths: badAgentsPaths,
		alloc: alloc, cp: cp, pinnedMain: pinnedMain, comp: comp, patch: patch,
	}); err == nil {
		t.Error("buildPreparedEnv with failing AGENTS.md read succeeded")
	}
	testutil.FakeProgram(t, "git", "#!/bin/sh\nexec \""+origGit+"\" \"$@\"\n")
	w.discardRunCache(t.Context(), "o/r", badAgentsPaths)

	badMatPaths, err := runner.SetupWorkspace(home, "run-badmat")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(badMatPaths.MaterialDir); err != nil {
		t.Fatal(err)
	}
	if _, err := w.buildPreparedEnv(t.Context(), prepEnv{
		vendorBin: aiProg, runID: "run-badmat", paths: badMatPaths,
		alloc: alloc, cp: cp, pinnedMain: pinnedMain, comp: comp, patch: patch,
	}); err == nil {
		t.Error("buildPreparedEnv without material dir succeeded")
	}
	w.discardRunCache(t.Context(), "o/r", badMatPaths)

	// reserveRun rejection on mismatched mainSHA and on allocation mismatch
	// (no diff cached -> Allocate returns Need instead of Start).
	now := time.Now().UTC().Round(0)
	badMainPrep := prep
	badMainPrep.mainSHA = "other"
	if ok, err := w.reserveRun(
		t.Context(), badMainPrep, now, now.Add(time.Hour),
	); err != nil || ok {
		t.Fatalf("reserveRun wrong main: ok=%v err=%v", ok, err)
	}
	if ok, err := w.reserveRun(
		t.Context(), prep, now, now.Add(time.Hour),
	); err != nil || ok {
		t.Fatalf("reserveRun uncached diff: ok=%v err=%v", ok, err)
	}
	// prepareAndStart discards cache cleanly when reserveRun rejects.
	if launched, refused, failedMain, pErr, dErr := w.prepareAndStart(
		t.Context(), alloc,
	); launched || !refused || failedMain != "" || pErr != nil || dErr != nil {
		t.Fatalf("prepareAndStart rejected reserve: %v %v %q %v %v",
			launched, refused, failedMain, pErr, dErr)
	}

	// If main moves in the database mid-preparation and preparation fails,
	// backoff is recorded against the failed mainSHA rather than the new main.
	newMainSHA := strings.Repeat("d", 40)
	movedMainVendor := fakeVendor{
		name:      "gemini",
		program:   aiProg,
		renderErr: errors.New("render hook broke"),
		onRender: func() {
			execSQL(t, home,
				`update state set value = json_set(value, `+
					`'$.main."o/r".sha', '`+newMainSHA+`') `+
					`where name = 'github'`)
		},
	}
	wMoved := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK,
		Vendors: runner.NewVendors(movedMainVendor),
		Log:     log, Wake: make(chan struct{}, 1),
	})
	if started, refused, inter, err := wMoved.startAllocated(
		t.Context(), alloc, time.Time{},
	); err != nil || started || refused || inter {
		t.Fatalf("moved-main prep failure = %v %v %v %v",
			started, refused, inter, err)
	}
	oldKey := prepKey{"o/r", repo.mainSHA, repo.head1, alloc.Role}
	newKey := prepKey{"o/r", newMainSHA, repo.head1, alloc.Role}
	if _, ok := wMoved.prepFails[oldKey]; !ok {
		t.Fatalf("expected backoff on failed main %q, got %+v",
			repo.mainSHA, wMoved.prepFails)
	}
	if _, ok := wMoved.prepFails[newKey]; ok {
		t.Fatalf("backoff leaked onto moved main %q: %+v",
			newMainSHA, wMoved.prepFails)
	}
	// Restore original main SHA for the double-refused check below.
	execSQL(t, home,
		`update state set value = json_set(value, `+
			`'$.main."o/r".sha', '`+repo.mainSHA+`') `+
			`where name = 'github'`)

	// Double-refused reservation guard exits allocateLoop with backoff cleanly:
	// swap settingsBlobId after prepareRun reads it and before reserveRun runs.
	flipVendor := fakeVendor{
		name:    "gemini",
		program: aiProg,
		onFind: func() {
			execSQL(t, home,
				`update state set value = json_set(value, `+
					`'$.main."o/r".settingsBlobId', '`+repo.blobID+`') `+
					`where name = 'github'`)
		},
		onRender: func() {
			execSQL(t, home,
				`update state set value = json_set(value, `+
					`'$.main."o/r".settingsBlobId', 'changed-mid-prep') `+
					`where name = 'github'`)
		},
	}
	wFlip := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK,
		Vendors: runner.NewVendors(flipVendor),
		Log:     log, Wake: make(chan struct{}, 1),
	})
	if err := wFlip.diffs.acquire(t.Context(), diffTarget{
		"o/r#1", "o/r", repo.mainSHA, repo.head1,
	}); err != nil {
		t.Fatal(err)
	}
	backoffDue, _, _, inter, err := wFlip.allocateLoop(
		t.Context(), false, time.Time{},
	)
	if err != nil || inter || backoffDue.IsZero() {
		t.Fatalf("double-refused allocateLoop: due=%v inter=%v err=%v",
			backoffDue, inter, err)
	}
}

func TestLifecycleLaunchErrorsAndExpandFetcher(t *testing.T) {
	home := t.TempDir()
	s := openTestStore(t, home)
	prog := writeFakeProgram(t, "ok-ai", "#!/bin/sh\n")
	fakeZK := writeFakeProgram(t, "zk", "#!/bin/sh\n")
	vendors := testVendors(prog)
	w := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	now := time.Now().UTC().Round(0)
	paths, err := runner.SetupWorkspace(home, "run-launch-err")
	if err != nil {
		t.Fatal(err)
	}
	insertRunningRow(t, s, store.Run{
		ID: "run-launch-err", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: "h1", MainSHA: "m1", FormVersion: 1,
		State: store.RunRunning, WorktreePath: paths.CheckoutDir,
		OutputPath: paths.OutputDir, Marker: "mk1",
		StartedAt: now, DeadlineAt: now.Add(time.Hour),
	})
	badPrep := preparedRun{
		runID: "run-launch-err", alloc: Allocation{Repository: "o/r"},
		paths: paths, step: runner.PreparedStep{},
	}
	if launched, err := w.launchReserved(
		t.Context(), badPrep, now, now.Add(time.Hour),
	); err != nil || launched {
		t.Fatalf("launchReserved launch err = %v, %v", launched, err)
	}
	got, ok, err := store.ReadRun(t.Context(), s, "run-launch-err")
	if err != nil || !ok || got.State != store.RunFailed {
		t.Fatalf("failed launch run = %+v, ok=%v, err=%v", got, ok, err)
	}

	// launchReserved when RecordRunProcess fails (unknown run ID) aborts session.
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)
	paths2, err := runner.SetupWorkspace(home, "run-rec-err")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths2.CheckoutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	recStep, err := vendors.PrepareControls(runner.ControlOptions{
		Home: home, Program: fakeZK, Vendor: "gemini", VendorProgram: prog,
		RunID: "run-not-in-db", Model: "m", Prompt: "hi", Paths: paths2,
		FormSpec: form.Spec{
			Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	recErrPrep := preparedRun{
		runID: "run-not-in-db", alloc: Allocation{Repository: "o/r"},
		paths: paths2, step: recStep,
	}
	if launched, err := w.launchReserved(
		t.Context(), recErrPrep, now, now.Add(time.Hour),
	); err == nil || launched {
		t.Fatalf("launchReserved RecordRunProcess err = %v, %v", launched, err)
	}

	// expandWithFetcher fetch error and depth limit.
	baseInst := InstructionInput{
		Role: assemblepullrequest.StepReview, Repository: "o/r", Number: 1,
		Round: 1, Reviewer: "Gemini", HeadSHA: "a", MainSHA: "b",
		CheckoutDir: "/c", MaterialDir: "/m", ScratchDir: "/s",
		ResultFile: "/r", FormVersion: form.Version,
	}
	fetchErr := errors.New("read failed")
	if _, err := expandWithFetcher(baseInst, func(string) ([]byte, error) {
		return nil, fetchErr
	}); !errors.Is(err, fetchErr) {
		t.Fatalf("expandWithFetcher fetchErr = %v", err)
	}
	hop := 0
	if _, err := expandWithFetcher(baseInst, func(p string) ([]byte, error) {
		hop++
		if p == SheetReview {
			return []byte("H\n---\n[Include: n](n1.md)\n"), nil
		}
		return fmt.Appendf(nil, "[Include: n](n%d.md)\n", hop+1), nil
	}); err == nil || !strings.Contains(err.Error(), "depth limit") {
		t.Fatalf("expandWithFetcher depth limit = %v", err)
	}
}

func TestLifecycleSettleCancelOrphanAndCleanup(t *testing.T) {
	home := t.TempDir()
	s := openTestStore(t, home)
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	mainSHA, headSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
	pull := makePullRequest(t, 1, "feat[SPA-10]: settle", headSHA, t0, false)
	iss := linear.Issue{
		ID: "i1", Identifier: "SPA-10", Title: "Settle",
		Description: "## Acceptance criteria\n\n- **AC1:** one.\n",
	}
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: mainSHA, blobID: "b1", cfgText: lifecycleConfig,
		issues: []linear.Issue{iss}, pulls: []github.PullRequest{pull},
	})
	w := NewWorker(Options{
		Store: s, Home: home, Vendors: testVendors("/bin/sh"),
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})

	// Settle: posting run is skipped; cancelled run (head changed) preserves
	// late raw result bytes.
	insertRunningRow(t, s, store.Run{
		ID: "run-already-posting", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: headSHA, MainSHA: mainSHA, FormVersion: 1,
		State: store.RunRunning, Marker: "m-post", StartedAt: t0,
	})
	if err := s.TransitionRun(t.Context(), store.RunTransition{
		ID: "run-already-posting", FromState: store.RunRunning,
		ToState: store.RunPosting, Verdict: "nothing must change",
		ResultJSON: validResultJSON(), EndedAt: t0.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	pathsCancel := runner.MakePaths(home, "run-cancel")
	writeEndedArtifacts(t, endedArtifacts{
		runID: "run-cancel", runDir: pathsCancel.RunDir,
		outDir: pathsCancel.OutputDir, endedAt: t0.Add(time.Minute),
		resultJSON: validResultNoCriteriaJSON(),
	})
	insertRunningRow(t, s, store.Run{
		ID: "run-cancel", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: strings.Repeat("c", 40), MainSHA: mainSHA,
		FormVersion: 1, State: store.RunRunning,
		WorktreePath: pathsCancel.CheckoutDir, OutputPath: pathsCancel.OutputDir,
		Marker: "m-cancel", StartedAt: t0, DeadlineAt: t0.Add(time.Hour),
	})
	if res, err := w.settleRunning(t.Context()); err != nil || res.hasLive {
		t.Fatalf("settleRunning(cancel): res=%+v err=%v", res, err)
	}
	cancelled, _, err := store.ReadRun(t.Context(), s, "run-cancel")
	if err != nil || cancelled.State != store.RunCancelled ||
		!strings.Contains(cancelled.ResultJSON, "nothing must change") {
		t.Fatalf("cancelled run = %+v, %v", cancelled, err)
	}

	// runCancelled covers: unchanged, criteria changed, ended (merged).
	critRun := store.Run{
		Repository: "o/r", Number: 1, HeadSHA: headSHA,
		Criteria: "## Acceptance criteria\n\n- **AC1:** one.",
	}
	if c, _, err := w.runCancelled(t.Context(), critRun); err != nil || c {
		t.Fatalf("unchanged runCancelled = %v, %v", c, err)
	}
	critRun.Criteria = "old criteria"
	if c, reason, err := w.runCancelled(t.Context(), critRun); err != nil ||
		!c || !strings.Contains(reason, "criteria") {
		t.Fatalf("criteria changed = %v %q %v", c, reason, err)
	}
	closedPull := pull
	closedPull.State = "MERGED"
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: mainSHA, blobID: "b1", cfgText: lifecycleConfig,
		pulls: []github.PullRequest{closedPull},
	})
	if c, _, err := w.runCancelled(t.Context(), critRun); err != nil || !c {
		t.Fatalf("merged runCancelled = %v, %v", c, err)
	}

	// finalizeRun handles ErrRunState cleanly. If cleanup fails AFTER
	// TransitionRun persists posting, the run stays safely in posting while
	// pendingCleanups keeps retrying via recheckDue (never liveDue) until
	// cleanup succeeds.
	if res, err := w.finalizeRun(
		t.Context(), store.Run{ID: "run-cancel"}, runner.Observation{},
		runner.EndedDecision{Outcome: runner.EndFailed, EndedAt: t0},
	); err != nil || res.hasLive {
		t.Fatalf("finalizeRun ErrRunState = res:%+v err:%v", res, err)
	}
	// Foreign or outside WorktreePath is rejected by ownedRunDir: settleOneRun
	// fails visibly on unreadable gate policy and finalizeRun leaves it intact.
	foreignDir := t.TempDir()
	foreignWT := filepath.Join(foreignDir, "checkout")
	if err := os.MkdirAll(foreignWT, 0o700); err != nil {
		t.Fatal(err)
	}
	foreignOut := runner.MakePaths(home, "run-foreign").OutputDir
	if err := os.MkdirAll(foreignOut, 0o700); err != nil {
		t.Fatal(err)
	}
	rawEndForeign, err := json.Marshal(ai.EndedRecord{
		RunID: "run-foreign", ExitCode: 0, EndedAt: t0.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		ai.EndedFile: string(rawEndForeign),
		ai.OutFile:   `{"conversation_id":"c","status":"SUCCESS","response":"ok"}`,
	} {
		if err := os.WriteFile(
			filepath.Join(foreignOut, name), []byte(body), 0o600,
		); err != nil {
			t.Fatal(err)
		}
	}
	foreignRun := store.Run{
		ID: "run-foreign", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: headSHA,
		Criteria: "## Acceptance criteria\n\n- **AC1:** one.",
		MainSHA:  mainSHA, FormVersion: 1,
		State: store.RunRunning, WorktreePath: foreignWT, OutputPath: foreignOut,
		Marker: "m-foreign", StartedAt: t0, DeadlineAt: t0.Add(time.Hour),
	}
	// Restore open pull request so runCancelled does not cancel run-foreign.
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: mainSHA, blobID: "b1", cfgText: lifecycleConfig,
		issues: []linear.Issue{iss}, pulls: []github.PullRequest{pull},
	})
	insertRunningRow(t, s, foreignRun)
	if res, err := w.settleOneRun(t.Context(), foreignRun); err != nil ||
		res.hasLive {
		t.Fatalf("settleOneRun(foreign): res=%+v err=%v", res, err)
	}
	gotForeign, _, err := store.ReadRun(t.Context(), s, "run-foreign")
	if err != nil || gotForeign.State != store.RunFailed ||
		!strings.Contains(gotForeign.Reason, "gate policy unreadable") {
		t.Fatalf("foreign run = %+v, %v", gotForeign, err)
	}
	if _, err := os.Stat(foreignWT); err != nil {
		t.Errorf("foreign worktree was unexpectedly removed: %v", err)
	}

	symRun := filepath.Join(runner.RunsRoot(home), "run-sym-fail")
	if err := os.MkdirAll(runner.RunsRoot(home), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), symRun); err != nil {
		t.Fatal(err)
	}
	insertRunningRow(t, s, store.Run{
		ID: "run-sym-fail", Repository: "o/r", Number: 2,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: headSHA, MainSHA: mainSHA, FormVersion: 1,
		State:        store.RunRunning,
		WorktreePath: filepath.Join(symRun, "checkout"),
		Marker:       "m-sym", StartedAt: t0, DeadlineAt: t0.Add(time.Hour),
	})
	if res, err := w.finalizeRun(
		t.Context(), store.Run{
			ID:           "run-sym-fail",
			WorktreePath: filepath.Join(symRun, "checkout"),
		}, runner.Observation{},
		runner.EndedDecision{
			Outcome: runner.EndPosting, EndedAt: t0,
			Form: &form.Result{Verdict: "nothing must change"},
		},
	); err != nil || !res.hasLive || !res.liveDue.IsZero() ||
		res.recheckDue.IsZero() {
		t.Fatalf("finalizeRun cleanup fail = res:%+v err:%v", res, err)
	}
	persisted, found, err := store.ReadRun(t.Context(), s, "run-sym-fail")
	if err != nil || !found || persisted.State != store.RunPosting {
		t.Fatalf("run not persisted before cleanup: %+v %v %v",
			persisted, found, err)
	}
	// Next settleRunning retries cleanup, still fails while symlink exists,
	// setting ONLY recheckDue (never liveDue); removing obstacle clears it.
	if res, err := w.settleRunning(t.Context()); err != nil ||
		!res.hasLive || !res.liveDue.IsZero() || res.recheckDue.IsZero() {
		t.Fatalf("held pendingCleanup settleRunning = %+v %v", res, err)
	}
	if err := os.Remove(symRun); err != nil {
		t.Fatal(err)
	}
	if res, err := w.settleRunning(t.Context()); err != nil || res.hasLive ||
		len(w.pendingCleanups) != 0 {
		t.Fatalf("cleared pendingCleanup settleRunning = %+v %v %+v",
			res, err, w.pendingCleanups)
	}

	// reconcileOrphanCache keeps live dirs, removes orphans.
	livePaths, err := runner.SetupWorkspace(home, "run-still-live")
	if err != nil {
		t.Fatal(err)
	}
	orphanPaths, err := runner.SetupWorkspace(home, "run-orphan")
	if err != nil {
		t.Fatal(err)
	}
	insertRunningRow(t, s, store.Run{
		ID: "run-still-live", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: headSHA, MainSHA: mainSHA, FormVersion: 1,
		State: store.RunRunning, WorktreePath: livePaths.CheckoutDir,
		OutputPath: livePaths.OutputDir, Marker: "m-live",
		StartedAt: t0, DeadlineAt: t0.Add(time.Hour),
	})
	if err := w.reconcileOrphanCache(t.Context()); err != nil {
		t.Fatalf("reconcileOrphanCache: %v", err)
	}
	if _, err := os.Stat(livePaths.RunDir); err != nil {
		t.Errorf("live run dir removed: %v", err)
	}
	if _, err := os.Lstat(orphanPaths.RunDir); !os.IsNotExist(err) {
		t.Errorf("orphan run dir still exists: %v", err)
	}
}

func TestLifecycleSynctestDeadlinesBackoffAndErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().UTC().Round(0)
		// boundByDeadline: zero returns parent; past deadline cancels child only.
		c0, cancel0 := boundByDeadline(t.Context(), time.Time{})
		defer cancel0()
		if c0 != t.Context() {
			t.Fatal("zero deadline created child ctx")
		}
		c1, cancel1 := boundByDeadline(t.Context(), now.Add(time.Second))
		defer cancel1()
		<-time.After(time.Second)
		synctest.Wait()
		if c1.Err() == nil || t.Context().Err() != nil {
			t.Fatalf("deadline ctx=%v parent=%v", c1.Err(), t.Context().Err())
		}

		// applyPrepBackoff blocks during 5m window, expires cleanly at due.
		pk := prepKey{"o/r", "m1", "h1", assemblepullrequest.StepReview}
		fails := map[prepKey]prepFailure{
			pk: {reason: "prep broke", due: now.Add(diffRetryDelay)},
		}
		facts := assemblepullrequest.Facts{
			Repository: "o/r", MainSHA: "m1", HeadSHA: "h1",
		}
		baseDec := assemblepullrequest.Decision{
			HasInput: true,
			Actions: []workflow.Action{
				{Kind: workflow.ActionStart, Step: assemblepullrequest.StepReview},
				{
					Kind: workflow.ActionWait,
					Step: assemblepullrequest.StepSecurityReview,
				},
			},
		}
		blocked := applyPrepBackoff(now, facts, baseDec, fails)
		if blocked.Actions[0].Kind != workflow.ActionWait ||
			blocked.Actions[0].Reason != "prep broke" {
			t.Fatalf("active backoff = %+v", blocked.Actions)
		}
		unblocked := applyPrepBackoff(
			now.Add(diffRetryDelay), facts, baseDec, fails,
		)
		if unblocked.Actions[0].Kind != workflow.ActionStart || len(fails) != 0 {
			t.Fatalf("expired backoff = %+v fails=%+v", unblocked.Actions, fails)
		}

		// Failing pendingCleanup sets 5s recheckDue (NOT liveDue), so another
		// pull request's 10s fetch bounded by res.liveDue is NOT cut off while
		// sweep still schedules a 5s recheck wakeup.
		sHome := t.TempDir()
		sStore := openTestStore(t, sHome)
		symFail := filepath.Join(runner.RunsRoot(sHome), "run-sym-synctest")
		if err := os.MkdirAll(runner.RunsRoot(sHome), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), symFail); err != nil {
			t.Fatal(err)
		}
		sw := NewWorker(Options{
			Store: sStore, Home: sHome,
			Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			Wake: make(chan struct{}, 1),
		})
		sw.pendingCleanups["run-sym-synctest"] = pendingCleanup{
			runDir: symFail,
		}
		res, err := sw.settleRunning(t.Context())
		if err != nil || !res.hasLive || !res.liveDue.IsZero() ||
			res.recheckDue.IsZero() {
			t.Fatalf("synctest settleRunning = %+v, %v", res, err)
		}
		fetchCtx, fetchCancel := boundByDeadline(t.Context(), res.liveDue)
		defer fetchCancel()
		<-time.After(2 * survivorRecheck)
		synctest.Wait()
		if fetchCtx.Err() != nil {
			t.Fatalf("recheckDue cut off 10s fetch: %v", fetchCtx.Err())
		}
		beforeSweep := time.Now().UTC().Round(0)
		sweepDue, err := sw.sweep(t.Context())
		if err != nil || !sweepDue.Equal(beforeSweep.Add(survivorRecheck)) {
			t.Fatalf("sweep due = %v, want %v (err=%v)",
				sweepDue, beforeSweep.Add(survivorRecheck), err)
		}
		if !sw.wait(t.Context(), sweepDue) {
			t.Fatal("wait returned false before recheckDue")
		}
		if elapsed := time.Since(beforeSweep); elapsed != survivorRecheck {
			t.Fatalf("wait elapsed = %v, want %v", elapsed, survivorRecheck)
		}
	})

	// Error paths: acquireForCandidate/startAllocated deadline interruption,
	// missing pull request, cleanup preservation on OpenCopy/RemoveWorktree err.
	repo := setupLifecycleRepo(t, lifecycleConfig)
	home := t.TempDir()
	s := openTestStore(t, home)
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	pull := makePullRequest(t, 1, "feat[SPA-0]: dead", repo.head1, t1, false)
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: repo.mainSHA, blobID: repo.blobID, cfgText: lifecycleConfig,
		pulls: []github.PullRequest{pull},
	})
	w := NewWorker(Options{
		Store: s, Home: home, Program: "/bin/sh",
		Vendors: testVendors("/bin/sh"),
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake:    make(chan struct{}, 1),
	})
	past := time.Now().UTC().Add(-time.Second)
	if inter, err := w.acquireForCandidate(
		t.Context(), Allocation{Repository: "o/r", Number: 1, Key: "o/r#1"},
		past,
	); err != nil || !inter {
		t.Fatalf("deadline-interrupted acquireForCandidate = %v, %v", inter, err)
	}
	if inter, err := w.acquireForCandidate(
		t.Context(), Allocation{Repository: "o/r", Number: 99, Key: "o/r#99"},
		time.Time{},
	); err != nil || inter {
		t.Fatalf("missing pull acquireForCandidate = %v, %v", inter, err)
	}
	if started, refused, inter, err := w.startAllocated(
		t.Context(), Allocation{
			Kind: AllocateStart, Repository: "o/r", Number: 1, Key: "o/r#1",
			Role: assemblepullrequest.StepReview, Round: 1,
			Input:  assemblepullrequest.Input{Head: repo.head1},
			Vendor: "gemini",
		}, past,
	); err != nil || started || refused || !inter {
		t.Fatalf("deadline-interrupted startAllocated = %v %v %v %v",
			started, refused, inter, err)
	}

	// cleanupRun errors when git copy cannot open AND leaves runDir intact;
	// RemoveWorktree error also leaves runDir intact.
	keptPaths, err := runner.SetupWorkspace(home, "run-wt-keep")
	if err != nil {
		t.Fatal(err)
	}
	wBadRoot := NewWorker(Options{
		Store: s, Home: home,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	wBadRoot.diffs = newDiffCache("/dev/null/bad-root")
	wBadRoot.discardRunCache(t.Context(), "o/r", keptPaths)
	if _, err := os.Stat(keptPaths.RunDir); err != nil {
		t.Errorf("runDir deleted despite OpenCopy failure: %v", err)
	}
	if err := w.diffs.acquire(t.Context(), diffTarget{
		"o/r#1", "o/r", repo.mainSHA, repo.head1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keptPaths.CheckoutDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testutil.FakeProgram(t, "git", "#!/bin/sh\n"+
		`case "$*" in *worktree\ remove*) exit 1 ;; esac`+"\n"+
		`exec "`+realGit+`" "$@"`+"\n")
	if err := w.cleanupRun(
		t.Context(), "o/r", keptPaths.CheckoutDir, keptPaths.RunDir,
	); err == nil {
		t.Error("cleanupRun with failing RemoveWorktree succeeded")
	}
	if _, err := os.Stat(keptPaths.RunDir); err != nil {
		t.Errorf("runDir deleted despite RemoveWorktree failure: %v", err)
	}
}

func TestLifecycleLiveWatchAndErrorBranches(t *testing.T) {
	repo := setupLifecycleRepo(t, lifecycleConfig)
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)

	// 1. Live running session watched within 1h deadline, then procErr on
	// cancelled StopRun past deadline, and releaseSession error on double call.
	home := t.TempDir()
	s := openTestStore(t, home)
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	pull1 := makePullRequest(t, 1, "feat[SPA-0]: one", repo.head1, t0, false)
	pull2 := makePullRequest(
		t, 2, "feat[SPA-0]: two", repo.head2, t0.Add(time.Minute), false,
	)
	seedLifecycleStore(t, s, lifecycleSeed{
		mainSHA: repo.mainSHA, blobID: repo.blobID, cfgText: lifecycleConfig,
		pulls: []github.PullRequest{pull2, pull1},
	})

	gateFile := filepath.Join(t.TempDir(), "release-live")
	readyFile := filepath.Join(t.TempDir(), "ready-live")
	prog := writeFakeProgram(t, "sleep-ai",
		"#!/bin/sh\ntrap '' TERM\n: > '"+readyFile+"'\n"+
			"while [ ! -f '"+gateFile+"' ]; do :; done\n")
	fakeZK := writeFakeProgram(t, "zk", "#!/bin/sh\n")
	vendors := testVendors(prog)
	w := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})

	paths, err := runner.SetupWorkspace(home, "run-watch")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths.CheckoutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	watchStep, err := vendors.PrepareControls(runner.ControlOptions{
		Home: home, Program: fakeZK, Vendor: "gemini", VendorProgram: prog,
		RunID: "run-watch", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: form.Spec{
			Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := runner.Launch(
		t.Context(), watchStep, "run-watch", paths.OutputDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(gateFile, []byte("go"), 0o600)
		_, _ = runner.StopRun(context.Background(), pending.Identity)
		<-pending.Done()
	})
	w.releaseSession("run-watch", pending)
	// Second release logs warning cleanly.
	w.releaseSession("run-watch", pending)
	for range 200 {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		<-time.After(5 * time.Millisecond)
	}
	now := time.Now().UTC().Round(0)
	liveRow := store.Run{
		ID: "run-watch", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: repo.head1, MainSHA: repo.mainSHA, FormVersion: 1,
		State: store.RunRunning, WorktreePath: paths.CheckoutDir,
		OutputPath: paths.OutputDir, PID: pending.Identity.PID,
		SessionID: pending.Identity.SessionID,
		ProcStart: pending.Identity.StartTime, Marker: "m-watch",
		StartedAt: now, DeadlineAt: now.Add(time.Hour),
	}
	insertRunningRow(t, s, liveRow)
	// Seed a second pull request so sweep exercises live watch alongside
	// starting #2 (or prep failure if prog is cleared).
	wNoProg := NewWorker(Options{
		Store: s, Home: home, Program: "", Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	due, err := wNoProg.sweep(t.Context())
	if err != nil || due.IsZero() {
		t.Fatalf("live watch sweep: due=%v err=%v", due, err)
	}
	// Expired deadline with short timeout fails StopRun -> procErr sets
	// recheckDue (NOT liveDue).
	expiredRow := liveRow
	expiredRow.DeadlineAt = now.Add(-time.Second)
	shortCtx, shortCancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer shortCancel()
	if res, err := w.settleOneRun(shortCtx, expiredRow); err != nil ||
		!res.hasLive || !res.liveDue.IsZero() || res.recheckDue.IsZero() {
		t.Fatalf("procErr settleOneRun: res=%+v err=%v", res, err)
	}

	// 2. evaluateSnapshot with 2 pull requests, existing run, and corrupt main.
	st, err := store.ReadState(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	snap := store.Snapshot[linear.Issue, github.PullRequest]{
		State:        st,
		PullRequests: []github.PullRequest{pull2, pull1},
		Runs:         []store.Run{liveRow},
	}
	if cands, err := w.evaluateSnapshot(snap, now); err != nil || len(cands) != 2 {
		t.Fatalf("evaluateSnapshot(2 pulls): len=%d err=%v", len(cands), err)
	}
	// ReserveRun error when a second followed repo has corrupt main JSON.
	if err := s.Follow(t.Context(), "o/bad", []store.Followed{
		{Repository: "o/bad", Project: "p1", Name: "bad"},
	}); err != nil {
		t.Fatal(err)
	}
	badOther := makePullRequest(t, 1, "feat[SPA-0]: x", repo.head1, t0, false)
	badOther.Repository.NameWithOwner = "o/bad"
	rawBadOther, err := json.Marshal(badOther)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, home,
		`insert into pull_requests values ('o/bad', 1, '', '`+
			strings.ReplaceAll(string(rawBadOther), "'", "''")+`')`,
		`update state set value = json_set(value, '$.main."o/bad"', 'bad') `+
			`where name = 'github'`)
	if _, err := w.reserveRun(t.Context(), preparedRun{
		mainSHA: repo.mainSHA, settingsBlob: repo.blobID,
		alloc: Allocation{Repository: "o/r"},
	}, now, now.Add(time.Hour)); err == nil {
		t.Error("reserveRun corrupt second repo succeeded")
	}
}

func TestLifecycleRemainingErrorPaths(t *testing.T) {
	testutil.ClearRepoEnv(t)
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)
	aiProg := writeFakeProgram(t, "fake-ai", "#!/bin/sh\n")
	fakeZK := writeFakeProgram(t, "zk", "#!/bin/sh\n")
	vendors := testVendors(aiProg)

	repo := setupLifecycleRepo(t, lifecycleConfig)
	noAgentsHome := t.TempDir()
	sNo := openTestStore(t, noAgentsHome)
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	pull := makePullRequest(t, 1, "feat[SPA-0]: no-agents", repo.head1, t0, false)
	seedLifecycleStore(t, sNo, lifecycleSeed{
		mainSHA: repo.mainSHA, blobID: "wrong-blob", cfgText: lifecycleConfig,
		pulls: []github.PullRequest{pull},
	})
	wNo := NewWorker(Options{
		Store: sNo, Home: noAgentsHome, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	alloc := Allocation{
		Kind: AllocateStart, Repository: "o/r", Number: 1, Key: "o/r#1",
		Role: assemblepullrequest.StepReview, Round: 1,
		Input:  assemblepullrequest.Input{Head: repo.head1},
		Vendor: "gemini", Model: "gemini-4-neon-xhigh",
		Path: assemblepullrequest.ScopeFull,
	}
	// Wrong blob fails fetchPinnedRepo inside prepareRun.
	if _, pErr, dErr := wNo.prepareRun(t.Context(), alloc); dErr != nil ||
		pErr == nil {
		t.Fatalf("wrong blob prepareRun: pErr=%v dErr=%v", pErr, dErr)
	}
	// allocateLoop interrupted on startAllocated when liveDue already elapsed.
	if err := wNo.diffs.acquire(t.Context(), diffTarget{
		"o/r#1", "o/r", repo.mainSHA, repo.head1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, inter, err := wNo.allocateLoop(
		t.Context(), false, time.Now().UTC().Add(-time.Second),
	); err != nil || !inter {
		t.Fatalf("allocateLoop startAllocated interrupted = %v, %v", inter, err)
	}

	// acquireForCandidate with empty main SHA returns false, nil.
	execSQL(t, noAgentsHome,
		`update state set value = json_set(value, '$.main', json('{}')) `+
			`where name = 'github'`)
	if inter, err := wNo.acquireForCandidate(
		t.Context(), alloc, time.Time{},
	); err != nil || inter {
		t.Fatalf("empty main acquireForCandidate = %v, %v", inter, err)
	}
	// Corrupt main triggers runCancelled buildFacts error.
	execSQL(t, noAgentsHome,
		`update state set value = `+
			`json_set(value, '$.main', json('{"o/r":"bad"}')) `+
			`where name = 'github'`)
	if _, _, err := wNo.runCancelled(
		t.Context(), store.Run{Repository: "o/r", Number: 1},
	); err == nil {
		t.Error("corrupt main runCancelled succeeded")
	}

	// reconcileOrphanCache with stored failed orphan + bad repo cleanup error,
	// and unreadable RunsRoot error.
	orpHome := t.TempDir()
	sOrp := openTestStore(t, orpHome)
	orpPaths, err := runner.SetupWorkspace(orpHome, "run-stored-orphan")
	if err != nil {
		t.Fatal(err)
	}
	insertRunningRow(t, sOrp, store.Run{
		ID: "run-stored-orphan", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: repo.head1, MainSHA: repo.mainSHA, FormVersion: 1,
		State: store.RunRunning, WorktreePath: orpPaths.CheckoutDir,
		OutputPath: orpPaths.OutputDir, Marker: "m-orp",
		StartedAt: t0, DeadlineAt: t0.Add(time.Hour),
	})
	if err := sOrp.TransitionRun(t.Context(), store.RunTransition{
		ID: "run-stored-orphan", FromState: store.RunRunning,
		ToState: store.RunFailed, EndedAt: t0.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	wOrp := NewWorker(Options{
		Store: sOrp, Home: orpHome, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	wOrp.diffs = newDiffCache("/dev/null/bad-root")
	if err := wOrp.reconcileOrphanCache(t.Context()); err != nil {
		t.Fatalf("reconcileOrphanCache stored orphan: %v", err)
	}
	if err := os.Chmod(runner.RunsRoot(orpHome), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(runner.RunsRoot(orpHome), 0o700) })
	if err := wOrp.reconcileOrphanCache(t.Context()); err != nil {
		t.Fatalf("reconcileOrphanCache unreadable root: %v", err)
	}

	testLifecycleDBDropErrors(t, repo, fakeZK, vendors, alloc)
}

func testLifecycleDBDropErrors(
	t *testing.T, repo lifecycleRepo, fakeZK string,
	vendors runner.Vendors, alloc Allocation,
) {
	t.Helper()
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	// 1. Dropped pull_requests hits prepareRun, settleRunning/settleOneRun,
	// runCancelled, and startAllocated/allocateLoop DB error paths.
	h1 := t.TempDir()
	s1 := openTestStore(t, h1)
	insertRunningRow(t, s1, store.Run{
		ID: "run-db-err", Repository: "o/r", Number: 1,
		Role: assemblepullrequest.StepReview, Round: 1, Vendor: "gemini",
		Model: "m", HeadSHA: repo.head1, MainSHA: repo.mainSHA, FormVersion: 1,
		State: store.RunRunning, Marker: "m-db", StartedAt: t0,
		DeadlineAt: t0.Add(time.Hour),
	})
	execSQL(t, h1, `drop table pull_requests`)
	w1 := NewWorker(Options{
		Store: s1, Home: h1, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	if _, _, dbErr := w1.prepareRun(t.Context(), alloc); dbErr == nil {
		t.Error("prepareRun dropped pull_requests succeeded")
	}
	if _, _, _, err := w1.startAllocated(
		t.Context(), alloc, time.Time{},
	); err == nil {
		t.Error("startAllocated dropped pull_requests succeeded")
	}
	if _, err := w1.settleRunning(t.Context()); err == nil {
		t.Error("settleRunning dropped pull_requests succeeded")
	}

	// 2. Dropped runs hits sweep->reconcileOrphanCache and finalizeRun DB
	// error path WITHOUT deleting gate.json or result.json on disk!
	h2 := t.TempDir()
	s2 := openTestStore(t, h2)
	pull := makePullRequest(t, 1, "feat[SPA-0]: x", repo.head1, t0, false)
	seedLifecycleStore(t, s2, lifecycleSeed{
		mainSHA: repo.mainSHA, blobID: repo.blobID, cfgText: lifecycleConfig,
		pulls: []github.PullRequest{pull},
	})
	execSQL(t, h2, `drop table runs`)
	w2 := NewWorker(Options{
		Store: s2, Home: h2, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	if _, err := w2.sweep(t.Context()); err == nil {
		t.Error("sweep dropped runs succeeded")
	}
	preservePaths := runner.MakePaths(h2, "run-preserve")
	writeEndedArtifacts(t, endedArtifacts{
		runID: "run-preserve", runDir: preservePaths.RunDir,
		outDir: preservePaths.OutputDir, endedAt: t0.Add(time.Minute),
		resultJSON: validResultNoCriteriaJSON(),
	})
	if _, err := w2.finalizeRun(
		t.Context(), store.Run{
			ID: "run-preserve", WorktreePath: preservePaths.CheckoutDir,
		}, runner.Observation{},
		runner.EndedDecision{Outcome: runner.EndPosting, EndedAt: t0},
	); err == nil {
		t.Error("finalizeRun dropped runs succeeded")
	}
	for _, keep := range []string{
		preservePaths.GatePath, preservePaths.ResultPath,
	} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("TransitionRun failure deleted %s: %v", keep, err)
		}
	}

	testAllocateLoopErrorsAndNoAgents(t, fakeZK, vendors)
}

func testAllocateLoopErrorsAndNoAgents(
	t *testing.T, fakeZK string, vendors runner.Vendors,
) {
	t.Helper()
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	// Build bare repo WITHOUT AGENTS.md to cover absent AGENTS.md path.
	work := t.TempDir()
	src := filepath.Join(work, "src")
	remotes := filepath.Join(work, "remotes")
	bare := filepath.Join(remotes, "o", "noagents.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit(work, "init", "-q", "-b", "main", src)
	for rel, body := range map[string]string{
		"a.go":                  "package a\n",
		".zhongkui/config.toml": lifecycleConfig,
		"docs/workflow/5a-review-a-pull-request.md": "H\n---\n" +
			"Review {PR} r{ROUND} ({REVIEWER}).\n",
	} {
		dst := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGit(src, "add", ".")
	runGit(src, "commit", "-q", "-m", "main")
	mainSHA := runGit(src, "rev-parse", "HEAD")
	blobID := runGit(src, "rev-parse", mainSHA+":.zhongkui/config.toml")
	runGit(src, "checkout", "-q", "-b", "b1")
	if err := os.WriteFile(
		filepath.Join(src, "a.go"), []byte("package a // b1\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	runGit(src, "add", ".")
	runGit(src, "commit", "-q", "-m", "b1")
	headSHA := runGit(src, "rev-parse", "HEAD")
	runGit(src, "checkout", "-q", "main")
	runGit(work, "clone", "-q", "--bare", src, bare)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	rewriteGit := "#!/bin/sh\n" +
		`root="` + remotes + `"` + "\n" +
		`real="` + realGit + `"` + "\n" +
		`first=1` + "\n" +
		`for arg in "$@"; do` + "\n" +
		`  if [ "$first" = 1 ]; then set --; first=0; fi` + "\n" +
		`  case "$arg" in` + "\n" +
		`  https://github.com/*) arg="$root/${arg#https://github.com/}" ;;` +
		"\n" +
		`  esac` + "\n" +
		`  set -- "$@" "$arg"` + "\n" +
		`done` + "\n" +
		`exec "$real" "$@"` + "\n"
	testutil.FakeProgram(t, "git", rewriteGit)

	home := t.TempDir()
	s := openTestStore(t, home)
	followed := []store.Followed{
		{Repository: "o/noagents", Project: "p1", Name: "one"},
	}
	rawMain, err := json.Marshal(github.RepositoryMain{
		SHA: mainSHA, SettingsStatus: github.SettingsPresent,
		SettingsText: lifecycleConfig, SettingsBlobID: blobID,
		RulesStatus:    github.RulesKnown,
		RequiredChecks: []github.RequiredCheck{{Name: "Lint", AppID: 15}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := makePullRequest(t, 1, "feat[SPA-0]: no-agents", headSHA, t0, false)
	p.Repository.NameWithOwner = "o/noagents"
	now := time.Now().UTC().Round(0)
	if err := errors.Join(
		s.Started(t.Context(), store.Service{PID: 1, Version: "v1", Started: now}),
		s.Follow(t.Context(), "o/noagents", followed),
		s.KeepLook(t.Context(), store.Linear, store.Look{
			Service: now, Following: followed, Asked: now, Answered: now,
		}),
		s.KeepLook(t.Context(), store.GitHub, store.Look{
			Service: now, Following: followed, Asked: now, Answered: now,
			Main: map[string]json.RawMessage{"o/noagents": rawMain},
		}, store.PullRequestAnswer([]store.PullRequest{{
			Repository: "o/noagents", Number: 1, Answer: p,
		}})),
	); err != nil {
		t.Fatal(err)
	}
	w := NewWorker(Options{
		Store: s, Home: home, Program: fakeZK, Vendors: vendors,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wake: make(chan struct{}, 1),
	})
	prep, pErr, dErr := w.prepareRun(t.Context(), Allocation{
		Kind: AllocateStart, Repository: "o/noagents", Number: 1,
		Key: "o/noagents#1", Role: assemblepullrequest.StepReview, Round: 1,
		Input:  assemblepullrequest.Input{Head: headSHA},
		Vendor: "gemini", Model: "gemini-4-neon-xhigh",
		Path: assemblepullrequest.ScopeFull,
	})
	if pErr != nil || dErr != nil {
		t.Fatalf("no-agents prepareRun: pErr=%v dErr=%v", pErr, dErr)
	}
	w.discardRunCache(t.Context(), "o/noagents", prep.paths)

	// Trigger allocateLoop acquireForCandidate error by canceling ctx during
	// fetch.
	fetchFlag := filepath.Join(t.TempDir(), "in-fetch")
	realGitFetch, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testutil.FakeProgram(t, "git", "#!/bin/sh\n"+
		`case "$*" in *fetch*) : > "`+fetchFlag+`"; while :; do :; done ;; esac`+
		"\n"+`exec "`+realGitFetch+`" "$@"`+"\n")
	cctx, ccancel := context.WithCancel(t.Context())
	fetchDone := make(chan struct{})
	go func() {
		defer close(fetchDone)
		for {
			if _, err := os.Stat(fetchFlag); err == nil {
				ccancel()
				return
			}
			<-time.After(2 * time.Millisecond)
		}
	}()
	if _, _, _, _, err := w.allocateLoop(cctx, false, time.Time{}); err == nil {
		t.Error("canceled allocateLoop(need) succeeded")
	}
	<-fetchDone

	// Restore rewriting fake git, cache diff, and drop runs during prepareRun
	// to cover allocateLoop startAllocated DB error path.
	testutil.FakeProgram(t, "git", rewriteGit)
	if err := w.diffs.acquire(t.Context(), diffTarget{
		"o/noagents#1", "o/noagents", mainSHA, headSHA,
	}); err != nil {
		t.Fatal(err)
	}
	dropDone := make(chan struct{})
	realGit2, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dropFlag := filepath.Join(t.TempDir(), "hit-worktree")
	testutil.FakeProgram(t, "git", "#!/bin/sh\n"+
		`case "$*" in *worktree\ add*) : > "`+dropFlag+`" ;; esac`+"\n"+
		`exec "`+realGit2+`" "$@"`+"\n")
	go func() {
		defer close(dropDone)
		for {
			if _, err := os.Stat(dropFlag); err == nil {
				execSQL(t, home, `drop table runs`)
				return
			}
			<-time.After(2 * time.Millisecond)
		}
	}()
	if _, _, _, _, err := w.allocateLoop(
		t.Context(), false, time.Time{},
	); err == nil {
		t.Error("allocateLoop startAllocated DB error succeeded")
	}
	<-dropDone
}
