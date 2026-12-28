// lifecycle.go prepares, reserves, launches and settles automated pull request
// review runs, persisting transitions before cleaning up run worktrees and
// caches.

package pullrequest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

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
	step                                 runner.PreparedStep
}

type prepEnv struct {
	vendorBin, runID string
	paths            runner.Paths
	alloc            Allocation
	snap             store.PullRequestSnapshot[linear.Issue, github.PullRequest]
	cfg              config.Config
	cp               git.Copy
	pinnedMain       git.Branch
	comp             git.Comparison
	patch            []byte
}

func (w *Worker) prepareAndStart(
	ctx context.Context, alloc Allocation,
) (launched, refused bool, failedMainSHA string, prepErr, dbErr error) {
	prep, prepErr, dbErr := w.prepareRun(ctx, alloc)
	if dbErr != nil || prepErr != nil {
		return false, false, prep.mainSHA, prepErr, dbErr
	}
	startedAt := time.Now().UTC().Round(0)
	deadlineAt := startedAt.Add(runner.RunTimeout)
	reserved, dbErr := w.reserveRun(ctx, prep, startedAt, deadlineAt)
	if dbErr != nil || !reserved {
		w.discardRunCache(ctx, alloc.Repository, prep.paths)
		return false, dbErr == nil, "", nil, dbErr
	}
	launched, dbErr = w.launchReserved(ctx, prep, startedAt, deadlineAt)
	return launched, false, "", nil, dbErr
}

func (w *Worker) prepareRun(
	ctx context.Context, alloc Allocation,
) (preparedRun, error, error) {
	if strings.TrimSpace(w.program) == "" {
		return preparedRun{}, errors.New("zk executable path is empty"), nil
	}
	vendorBin, err := w.vendors.Find(alloc.Vendor)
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
	failed := preparedRun{mainSHA: mainMeta.SHA}
	cp, pinnedMain, comp, patch, err := fetchPinnedRepo(
		ctx, w.diffs.root, alloc.Repository, mainMeta, alloc.Input.Head,
	)
	if err != nil {
		return failed, err, nil
	}
	runID, marker := "run-"+rand.Text(), rand.Text()
	paths, err := runner.SetupWorkspace(w.home, runID)
	if err != nil {
		return failed, err, nil
	}
	step, err := w.buildPreparedEnv(ctx, prepEnv{
		vendorBin, runID, paths, alloc, snap, cfg, cp, pinnedMain, comp, patch,
	})
	if err != nil {
		w.discardRunCache(ctx, alloc.Repository, paths)
		return failed, err, nil
	}
	return preparedRun{
		runID, marker, mainMeta.SHA, mainMeta.SettingsBlobID, alloc, paths, step,
	}, nil, nil
}

func (w *Worker) buildPreparedEnv(
	ctx context.Context, in prepEnv,
) (runner.PreparedStep, error) {
	if err := in.cp.AddWorktree(
		ctx, in.paths.CheckoutDir, in.alloc.Input.Head,
	); err != nil {
		return runner.PreparedStep{}, err
	}
	_, hasAgents, err := in.cp.Repo().BlobID(ctx, in.pinnedMain, "AGENTS.md")
	var agentsMD []byte
	if err == nil && hasAgents {
		agentsMD, err = in.cp.Repo().BaseFile(ctx, in.pinnedMain, "AGENTS.md")
	}
	if err != nil {
		return runner.PreparedStep{}, err
	}
	var linked *linear.Issue
	if in.alloc.Criteria.HasIssue && len(in.snap.Issues) == 1 {
		linked = &in.snap.Issues[0]
	}
	files, err := material.Render(material.Input{
		PullRequest: in.snap.PullRequest, MainSHA: in.pinnedMain.SHA,
		Issue: linked, ChangedFiles: in.comp.ChangedFiles,
		DiffPatch: in.patch, AgentsMD: agentsMD,
	})
	if err == nil {
		err = runner.WriteMaterialFiles(in.paths.MaterialDir, files)
	}
	if err != nil {
		return runner.PreparedStep{}, err
	}
	inst := buildInstructionInput(
		in.alloc, in.pinnedMain.SHA, in.snap.PullRequest.Title,
		in.cfg.Questions.SecurityReview != nil, in.paths,
	)
	prompt, err := expandWithFetcher(inst, func(p string) ([]byte, error) {
		return in.cp.Repo().BaseFile(ctx, in.pinnedMain, p)
	})
	if err != nil {
		return runner.PreparedStep{}, err
	}
	return w.vendors.PrepareControls(runner.ControlOptions{
		Home: w.home, Program: w.program,
		Vendor: in.alloc.Vendor, VendorProgram: in.vendorBin,
		RunID: in.runID, Model: in.alloc.Model, Prompt: prompt,
		GitDir: in.cp.Repo().Dir, Paths: in.paths,
		FormSpec: BuildFormSpec(in.alloc), AgentsMD: agentsMD,
	})
}

func (w *Worker) reserveRun(
	ctx context.Context, prep preparedRun, startedAt, deadlineAt time.Time,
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
			if !sameAllocation(Allocate(cands), prep.alloc) {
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
	pending, err := runner.Launch(
		ctx, prep.step, prep.runID, prep.paths.OutputDir,
	)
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
	w.watchSession(pending)
	return true, nil
}

func (w *Worker) ownedRunDir(run store.Run) string {
	paths := runner.MakePaths(w.home, run.ID)
	if run.WorktreePath == "" || run.WorktreePath != paths.CheckoutDir ||
		!runner.IsRunOwnedPath(w.home, paths.RunDir) {
		return ""
	}
	return paths.RunDir
}

func (w *Worker) settleOneRun(
	ctx context.Context, run store.Run,
) (settleResult, error) {
	cancelled, cancelReason, err := w.runCancelled(ctx, run)
	if err != nil {
		return settleResult{}, err
	}
	obs, dec, procErr := runner.ObserveAndSettle(ctx, w.vendors,
		runner.ObserveInput{
			Vendor: run.Vendor, RunID: run.ID,
			OutputDir: run.OutputPath, RunDir: w.ownedRunDir(run),
			Identity: runner.ProcessIdentity{
				PID: run.PID, SessionID: run.SessionID,
				StartTime: run.ProcStart,
			},
			DeadlineAt: run.DeadlineAt,
			Cancelled:  cancelled, CancelReason: cancelReason,
		})
	if procErr != nil {
		w.log.Warn("review process check or stop deferred", "run_id", run.ID,
			"error", procErr)
		return settleResult{hasLive: true, recheckDue: recheckAt()}, nil
	}
	if dec.Outcome == runner.EndWatch {
		return settleResult{hasLive: true, liveDue: run.DeadlineAt}, nil
	}
	return w.finalizeRun(ctx, run, obs, dec)
}

func (w *Worker) finalizeRun(
	ctx context.Context, run store.Run,
	obs runner.Observation, dec runner.EndedDecision,
) (settleResult, error) {
	tr := store.RunTransition{
		ID: run.ID, FromState: store.RunRunning, ToState: string(dec.Outcome),
		Reason: dec.Reason, Conversation: obs.ConversationID,
		EndedAt: dec.EndedAt,
	}
	var marshalErr error
	if dec.Form != nil {
		tr.Verdict = dec.Form.Verdict
		var raw []byte
		raw, marshalErr = json.Marshal(dec.Form)
		tr.ResultJSON = string(raw)
	} else if obs.ResultPresent {
		tr.ResultJSON = string(obs.ResultBytes)
	}
	err := marshalErr
	if err == nil {
		err = w.store.TransitionRun(ctx, tr)
	}
	if err != nil && !errors.Is(err, store.ErrRunState) {
		return settleResult{}, err
	}
	if runDir := w.ownedRunDir(run); runDir != "" {
		if cErr := w.cleanupRun(
			context.WithoutCancel(ctx), run.Repository, run.WorktreePath, runDir,
		); cErr != nil {
			w.pendingCleanups[run.ID] = pendingCleanup{
				run.Repository, run.WorktreePath, runDir,
			}
			w.log.Warn("review cleanup failed after persist; retrying later",
				"run_id", run.ID, "error", cErr)
			return settleResult{hasLive: true, recheckDue: recheckAt()}, nil
		}
	}
	return settleResult{}, nil
}
