// lifecycle.go prepares, reserves, launches and settles automated pull request
// review runs, and transitions finished runs out of running after cleanup.

package pullrequest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/runner/pullrequest/material"
	"github.com/spacelions/zhongkui/internal/store"
)

const survivorRecheck = 5 * time.Second

type preparedRun struct {
	runID, marker, mainSHA, settingsBlob string
	alloc                                Allocation
	paths                                runner.Paths
	inv                                  agy.Invocation
}

type prepEnv struct {
	agyBin, runID string
	paths         runner.Paths
	alloc         Allocation
	snap          store.PullRequestSnapshot[linear.Issue, github.PullRequest]
	cfg           config.Config
	cp            git.Copy
	pinnedMain    git.Branch
	comp          git.Comparison
	patch         []byte
}

func (w *Worker) prepareAndStart(
	ctx context.Context, alloc Allocation, maxLiveRuns int,
) (launched bool, prepErr, dbErr error) {
	prep, prepErr, dbErr := w.prepareRun(ctx, alloc)
	if dbErr != nil || prepErr != nil {
		return false, prepErr, dbErr
	}
	startedAt := time.Now().UTC().Round(0)
	deadlineAt := startedAt.Add(runner.RunTimeout)
	reserved, dbErr := w.reserveRun(ctx, prep, maxLiveRuns, startedAt, deadlineAt)
	if dbErr != nil || !reserved {
		w.discardRunCache(ctx, alloc.Repository, prep.paths)
		return false, nil, dbErr
	}
	launched, dbErr = w.launchReserved(ctx, prep, startedAt, deadlineAt)
	return launched, nil, dbErr
}

func (w *Worker) prepareRun(
	ctx context.Context, alloc Allocation,
) (preparedRun, error, error) {
	if strings.TrimSpace(w.program) == "" {
		return preparedRun{}, errors.New("zk executable path is empty"), nil
	}
	agyBin, err := agy.FindProgram()
	if err != nil {
		return preparedRun{}, err, nil
	}
	snap, err := store.ReadPullRequestSnapshot[
		linear.Issue, github.PullRequest,
	](ctx, w.store, alloc.Repository, alloc.Number, linkedIdentifier)
	if err != nil {
		return preparedRun{}, nil, err
	}
	mainMeta, cfg, err := verifySnapMain(snap, alloc.Repository)
	if err != nil {
		return preparedRun{}, err, nil
	}
	cp, pinnedMain, comp, patch, err := fetchPinnedRepo(
		ctx, w.diffs.root, alloc.Repository, mainMeta, alloc.Input.Head,
	)
	if err != nil {
		return preparedRun{}, err, nil
	}
	runID, marker := "run-"+rand.Text(), rand.Text()
	paths, err := runner.SetupWorkspace(w.home, runID)
	if err != nil {
		return preparedRun{}, err, nil
	}
	inv, err := w.buildPreparedEnv(ctx, prepEnv{
		agyBin, runID, paths, alloc, snap, cfg, cp, pinnedMain, comp, patch,
	})
	if err != nil {
		w.discardRunCache(ctx, alloc.Repository, paths)
		return preparedRun{}, err, nil
	}
	return preparedRun{
		runID, marker, mainMeta.SHA, mainMeta.SettingsBlobID, alloc, paths, inv,
	}, nil, nil
}

func (w *Worker) buildPreparedEnv(
	ctx context.Context, in prepEnv,
) (agy.Invocation, error) {
	if err := in.cp.AddWorktree(
		ctx, in.paths.CheckoutDir, in.alloc.Input.Head,
	); err != nil {
		return agy.Invocation{}, err
	}
	var linked *linear.Issue
	if in.alloc.Criteria.HasIssue && len(in.snap.Issues) == 1 {
		linked = &in.snap.Issues[0]
	}
	files := material.Render(material.Input{
		PullRequest: in.snap.PullRequest, MainSHA: in.pinnedMain.SHA,
		Issue: linked, ChangedFiles: in.comp.ChangedFiles, DiffPatch: in.patch,
	})
	if err := runner.WriteMaterialFiles(in.paths.MaterialDir, files); err != nil {
		return agy.Invocation{}, err
	}
	inst := buildInstructionInput(
		in.alloc, in.pinnedMain.SHA, in.snap.PullRequest.Title,
		in.cfg.Questions.SecurityReview != nil, in.paths,
	)
	prompt, err := expandWithFetcher(inst, func(p string) ([]byte, error) {
		return in.cp.Repo().BaseFile(ctx, in.pinnedMain, p)
	})
	if err != nil {
		return agy.Invocation{}, err
	}
	agentsMD, aErr := in.cp.Repo().BaseFile(ctx, in.pinnedMain, "AGENTS.md")
	if aErr != nil {
		agentsMD = nil
	}
	return runner.PrepareControls(runner.ControlOptions{
		Home: w.home, Program: w.program, AgyBin: in.agyBin, RunID: in.runID,
		Model: in.alloc.Model, Prompt: prompt, GitDir: in.cp.Repo().Dir,
		Paths: in.paths, FormSpec: BuildFormSpec(in.alloc), AgentsMD: agentsMD,
	})
}

func (w *Worker) reserveRun(
	ctx context.Context, prep preparedRun, maxLiveRuns int,
	startedAt, deadlineAt time.Time,
) (bool, error) {
	return store.ReserveRun[linear.Issue, github.PullRequest](
		ctx, w.store,
		func(snap store.Snapshot[linear.Issue, github.PullRequest]) (
			store.Run, bool, error,
		) {
			mainMeta, ok, err := decodeMain(
				snap.GitHub.Main, prep.alloc.Repository,
			)
			if err != nil || !ok || mainMeta.SHA != prep.mainSHA ||
				mainMeta.SettingsBlobID != prep.settingsBlob {
				return store.Run{}, false, err
			}
			cands, err := w.evaluateSnapshot(snap, startedAt)
			if err != nil {
				return store.Run{}, false, err
			}
			live := LiveCount(toAssembleRuns(snap.Runs))
			if !sameAllocation(Allocate(maxLiveRuns, live, cands), prep.alloc) {
				return store.Run{}, false, nil
			}
			a := prep.alloc
			return store.Run{
				ID: prep.runID, Repository: a.Repository, Number: a.Number,
				Role: a.Role, Round: a.Round, Vendor: a.Vendor, Model: a.Model,
				HeadSHA: a.Input.Head, Criteria: a.Input.Detail,
				MainSHA: prep.mainSHA, FormVersion: form.Version,
				State: store.RunRunning, WorktreePath: prep.paths.CheckoutDir,
				OutputPath: prep.paths.OutputDir, Marker: prep.marker,
				StartedAt: startedAt, DeadlineAt: deadlineAt,
			}, true, nil
		},
	)
}

func (w *Worker) launchReserved(
	ctx context.Context, prep preparedRun, startedAt, deadlineAt time.Time,
) (bool, error) {
	pending, err := runner.Launch(ctx, prep.inv, prep.runID, prep.paths.OutputDir)
	if err != nil {
		w.log.Warn("review launch failed", "run_id", prep.runID, "error", err)
		w.discardRunCache(ctx, prep.alloc.Repository, prep.paths)
		return false, w.store.TransitionRun(ctx, store.RunTransition{
			ID: prep.runID, FromState: store.RunRunning, ToState: store.RunFailed,
			Reason: err.Error(), EndedAt: time.Now().UTC().Round(0),
		})
	}
	err = w.store.RecordRunProcess(ctx, prep.runID, store.ProcessIdentity{
		PID: pending.Identity.PID, SessionID: pending.Identity.SessionID,
		ProcStart: pending.Identity.StartTime,
		StartedAt: startedAt, DeadlineAt: deadlineAt,
	})
	if err != nil {
		abortErr := pending.Abort()
		w.discardRunCache(ctx, prep.alloc.Repository, prep.paths)
		return false, errors.Join(err, abortErr)
	}
	w.releaseSession(prep.runID, pending)
	w.watchSession(prep.runID, pending)
	return true, nil
}

func (w *Worker) settleRunning(
	ctx context.Context,
) (liveCount int, nearest time.Time, err error) {
	unfinished, err := store.ReadUnfinishedRuns(ctx, w.store)
	if err != nil {
		return 0, time.Time{}, err
	}
	for _, run := range unfinished {
		if run.State != store.RunRunning {
			continue
		}
		live, dl, err := w.settleOneRun(ctx, run)
		if err != nil {
			return 0, time.Time{}, err
		}
		if live {
			liveCount++
			nearest = earlierDue(nearest, dl)
		}
	}
	return liveCount, nearest, nil
}

func (w *Worker) settleOneRun(
	ctx context.Context, run store.Run,
) (bool, time.Time, error) {
	cancelled, cancelReason, err := w.runCancelled(ctx, run)
	if err != nil {
		return false, time.Time{}, err
	}
	runDir := ""
	if run.WorktreePath != "" {
		runDir = filepath.Dir(run.WorktreePath)
	}
	obs, dec, procErr := runner.ObserveAndSettle(ctx, runner.ObserveInput{
		RunID: run.ID, OutputDir: run.OutputPath, RunDir: runDir,
		Identity: agy.ProcessIdentity{
			PID: run.PID, SessionID: run.SessionID, StartTime: run.ProcStart,
		},
		DeadlineAt: run.DeadlineAt, FallbackForm: fallbackFormSpec(run),
		Cancelled: cancelled, CancelReason: cancelReason,
	})
	if procErr != nil {
		w.log.Warn("review process check or stop deferred", "run_id", run.ID,
			"error", procErr)
		return true, time.Now().UTC().Round(0).Add(survivorRecheck), nil
	}
	if dec.Outcome == runner.EndWatch {
		return true, run.DeadlineAt, nil
	}
	return w.finalizeRun(ctx, run, obs, dec)
}

func (w *Worker) finalizeRun(
	ctx context.Context, run store.Run,
	obs runner.Observation, dec runner.EndedDecision,
) (bool, time.Time, error) {
	if run.WorktreePath != "" && runner.IsRunOwnedPath(w.home, run.WorktreePath) {
		if err := w.cleanupRun(
			ctx, run.Repository, run.WorktreePath, filepath.Dir(run.WorktreePath),
		); err != nil {
			w.log.Warn("review cleanup failed; retaining slot",
				"run_id", run.ID, "error", err)
			return true, time.Now().UTC().Round(0).Add(survivorRecheck), nil
		}
	}
	tr := store.RunTransition{
		ID: run.ID, FromState: store.RunRunning, ToState: string(dec.Outcome),
		Reason: dec.Reason, Conversation: obs.Output.ConversationID,
		EndedAt: dec.EndedAt,
	}
	if dec.Form != nil {
		tr.Verdict = dec.Form.Verdict
		if raw, mErr := json.Marshal(dec.Form); mErr == nil {
			tr.ResultJSON = string(raw)
		}
	} else if obs.ResultPresent {
		tr.ResultJSON = string(obs.ResultBytes)
	}
	err := w.store.TransitionRun(ctx, tr)
	if err == nil || errors.Is(err, store.ErrRunState) {
		w.forgetSession(run.ID)
		return false, time.Time{}, nil
	}
	return false, time.Time{}, err
}
