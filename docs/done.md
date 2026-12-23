# zhongkui: what "done" means

This document says what "done" means for a pull request to zhongkui, and why. How work moves through the steps, from the issue review to the hand-over, is in `docs/workflow/README.md`. The commands, thresholds and path lists that a program reads are in `.zhongkui/config.toml`; this document and `docs/workflow/README.md` explain them but do not repeat them. Where a check or command is not built yet, this document describes the plan. The workflows in `.github/workflows/` show what CI runs today, and "Which `zk` does the judging" explains which `zk` CI runs.

## Done

Done has two parts: the hard checks, which CI runs, and readiness, which `zk patrol` confirms before it asks for review. A change that only GitHub can run or enforce has one more step: after it takes effect, its acceptance criteria are checked on real pull requests, and the maintainer confirms the evidence (see "Evidence").

### Hard checks in CI

CI runs these checks on every push to a pull request. It never waits for anything that runs locally. The jobs that run the pull request's code each report their own result, and so does Build zk from main, which runs before them; the ruleset for the default branch requires all these results and accepts them only from GitHub Actions. Checks that need only the diff and data from Linear, such as the protected-files check, run in CI's verdict job, which never runs the pull request's code; the zhongkui GitHub App posts their results, and the ruleset accepts those only from the App. Without these limits, anyone with write access, including an agent working under the maintainer's account, could post a passing result or commit status under a required check's name. Every workflow that runs pull request code gets a read-only token, never one that can write check results or commit statuses, and the repository's default token permission is read-only too: otherwise the pull request's own code could post a passing result in GitHub Actions' name. One gap is accepted (SPA-182): the jobs that run pull request code use caches, and a pull request's own code can poison the caches its runs save, or its workflow can be changed on one push to do so and changed back on the next; either can make its own lint, tests and security scan pass falsely.

1. **Every acceptance criterion has an end-to-end test.** There are two exceptions: a change that only GitHub can run or enforce, and a criterion that changes no behavior (see "Evidence"). Each test names the criterion it proves, and the test results come from the latest commit. Unit tests count toward coverage, but they are not evidence for a criterion.
2. **A bug fix proves the bug.** When the linked Linear issue has the Bug label, at least one of the tests for the issue's criteria must fail on the old program, and all of them must pass on the new one (see "Bug-fix tests"). The exception for a change that only GitHub can run or enforce applies here too.
3. **No new rule violations.** golangci-lint and the custom analyzers report nothing beyond the baseline (see "Baseline").
4. **Coverage stays at or above the threshold.** Coverage counts the statements that `go test` and the end-to-end tests run. For the end-to-end runs, CI builds `zk` with coverage turned on and merges the results. Two numbers must meet the threshold: the coverage of the whole repository, and the coverage of the code that this pull request adds or changes, so that untested new code cannot hide behind the total. Lines that are not statements, such as comments and type declarations, do not count. A few packages that only wire things together or only help tests are left out, and `.zhongkui/config.toml` lists them.
5. **The declared commands pass.** Building, the tests and the security scanners (secrets scanning and the checks for vulnerable dependencies) are commands declared in `.zhongkui/config.toml`, and each must pass.
6. **No protected file changed** (see `docs/workflow/README.md`, "Protected files").

A documentation-only change changes no behavior, so it skips checks 1 and 2, and acceptance (the review by the acceptance agent). A planned pull request that changes only protected documents gets the protected-document review instead (see `docs/workflow/5-pr-review.md`, "Which review a pull request gets").

### Ready for review

`zk patrol` moves an issue to Code Awaiting Approval only when the hard checks pass (with one exception for the protected-files check, described below), and also:

- the local-only end-to-end tests pass (see "Evidence");
- the acceptance report for the latest commit, which is the maintainer's page at the top of the pull request description (see `docs/workflow/6-handoff.md`), is up to date, and the terminal recording is posted when there is command-line behavior to show (see `docs/workflow/5-pr-review.md`, "Terminal recording"); every finding in the reviews is handled. Documentation-only changes that change no protected file have only the page, because they skip acceptance; a planned protected-document pull request has the protected-document review and its page instead;
- no clarification is waiting for an answer;
- every comment from a member (anyone with write access to the repository) has been handled.

CI never checks these, so it never waits for the maintainer's machine.

The exception: a failing protected-files check never holds up a code pull request when the only protected files it changes are protected documents (see `docs/workflow/README.md`, "Keeping documents current"), nor a planned pull request that changes protected files, which the maintainer admin-merges (see `docs/workflow/4-push-and-ci.md`, "Done").

The acceptance report answers two kinds of question: whether the tests fully check each acceptance criterion, and whether the structure stayed on track. Both kinds use the soft rules in `docs/rules/soft.md`. The structure questions also ask two things about the protected documents: whether the change made any statement in them out of date, and whether its edits to them only bring statements up to date without changing a rule.

A pull request without a linked issue gets every check except the ones about behavior. Its report says that behavior was not verified. Acceptance criteria written in a pull request description do not count, because the coding agent wrote them.

## Baseline

The baseline, `.zhongkui/baseline.toml`, lists the violations that already existed when a hard rule was added. Each entry records a file, a rule, and how many violations of that rule the file has, but never line numbers. A check fails when a file has more violations of a rule than its entry allows, so moving code around inside a file breaks nothing.

- A rules pull request that adds a hard rule includes that rule's baseline entries in the same pull request, so the main branch keeps passing its checks after the merge.
- Other pull requests never edit the baseline. When one of them fixes listed violations, an entry then allows more violations than the file still has. The next rules pull request lowers that entry.
- So the baseline grows only together with a new hard rule.

## Bug-fix tests

For an issue with the Bug label, CI builds `zk` from the base commit. Then it takes the testscript files that the pull request adds or changes and that name the issue's criteria, and runs them against that old `zk`, using the pull request's own test runner. At least one of them must fail its own checks; a build failure does not count. All of them must pass against the pull request's `zk`.

Offline and live tests (see "Evidence") do this in CI. Local-only tests do it in `zk patrol`, and the report marks the result "verified locally only".

A bug fix for a change that only GitHub can run or enforce cannot run this check. Instead, its evidence shows the bug before the change, such as an earlier failing run, and the fix working on a real pull request after the change takes effect (see "Evidence").

## Evidence

zhongkui is a command-line program, so the evidence for its acceptance criteria is testscript files in `e2e/`, with two exceptions, described at the end of this section. Each file runs the compiled `zk` in a temporary directory and records the commands, their output and their exit codes. That transcript is the evidence, and the same file runs in CI.

- **Offline** tests are the default and involve nothing outside the machine.
- **Live** tests run only when the `live` build tag is set. They cover everything that talks to GitHub or Linear. They run against a real test GitHub organization and a real test Linear workspace, never against fakes. Their credentials reach only that organization and that workspace, never a real repository or issue. Each run uses names with a random prefix and cleans up after itself. A scheduled CI job deletes anything left behind by a run that died before it could clean up. CI runs live tests on every pull request from this repository. It skips them, and lists them as not verified, in two cases: pull requests from forks, which get no test credentials, and documentation-only changes. There is no test GitHub organization yet. Until there is one, offline tests run the code that talks to GitHub against a local fake server that records each request.
- **Local-only** tests are tagged, and they run only on the maintainer's machine. The report marks them "verified locally only".

Real calls to `claude` and `agy` happen only in smoke tests, which run only when their tag is set by hand. Every other test uses fake `claude` and `agy` binaries on `PATH`.

The first exception is a criterion that changes no behavior: a change to tests or documents, or "the behavior stays the same" in a refactoring. Its evidence is the check that the criterion itself names, such as a search or the existing tests passing. The maintainer approved that check with the issue, so a coding agent cannot choose it later. The pull request shows the result of the check, the reviewer runs it again, and CI lists the criterion as not verified by an end-to-end test. A criterion that adds or changes behavior never counts as one of these.

The second exception is a change that only GitHub can run or enforce. It covers only CI workflows, repository settings and rulesets, because testscript cannot run or enforce them. Code in `zk` never counts as such a change, even code that runs in CI, writes workflows or talks to GitHub, because testscript can run that code.

- **Before the change takes effect**, when the change has a pull request in this repository, CI skips checks 1 and 2 and lists its acceptance criteria as not verified. A workflow is a protected file, so the maintainer reviews its pull request and admin-merges it.
- **After the change takes effect**, each acceptance criterion is checked on real pull requests.
- **Evidence:** each criterion needs a link to the check result, workflow run or pull request that proves it, with the criterion named next to the link. The links go on the pull request that made the change. When there is no pull request, the maintainer posts them on the Linear issue. The maintainer confirms that the links prove every criterion. Until then, the change is not done.

## Environment

Every declared command runs inside the project's Nix flake, pinned by `flake.lock`. So a laptop and CI use the same tools. A command that did not run inside the flake is reported as not verified.

## Which `zk` does the judging

The `zk` already merged on the main branch judges zhongkui's own pull requests. CI builds `zk` from main and runs it against the pull request. It never runs the version that the pull request is changing, so a pull request cannot change its own judge. A new check takes effect on the next pull request after it is merged, without waiting for a release. Releases are only for other projects.

On main today, `zk verify` reads `.zhongkui/config.toml`, runs the declared commands and checks protected files, and `zk verdict` posts the protected-files check as the zhongkui GitHub App. In `.github/workflows/ci.yml`, the first job, Build zk from main, gets the `zk` of main's latest commit: it reuses the copy that main's own CI run for that commit saved, and builds it from that commit when there is none. It never touches the pull request's code and uses no cache, since a pull request's code can write to that pull request's caches. It hands `zk` to the Lint, Tests and coverage and Security jobs with its SHA-256 fingerprint, and each of them checks the fingerprint before it runs `zk verify --only lint`, `--only build` or `--only security`; Tests and coverage runs the pull request's code, which could in theory replace the `zk` that Build zk from main hands over. Tests and coverage still runs `go test` with coverage directly, until `zk` checks coverage (M4). CI's verdict job, in `.github/workflows/verdict.yml`, builds `zk` from main itself to post the protected-files check. The stabilization period starts later, when M5 is done: `zk patrol` then produces the reviews and acceptance reports that the period checks.

## Test rules

- Do not add skips, sleeps or retries to make a test pass.
- Agents never delete a failing or flaky test to make the checks pass. When they cannot find the root cause, they stop and ask. Only the maintainer decides to delete a test, for example when an acceptance criterion changed.

Both kinds of change show up as highlights (see `docs/workflow/6-handoff.md`, "Highlighted, not failed"), so the maintainer sees them.

A test that runs git must not inherit the environment variables that `git rev-parse --local-env-vars` lists. A git hook exports some of them, such as `GIT_DIR`, and they would point the test's git at the repository being pushed. Go tests unset them first, and testscript scripts never inherit them.

## Not verified

Every report lists what it could not verify: a command that did not run, live tests that were skipped, a check that hit an error, a criterion that changes no behavior and so has no end-to-end test, or acceptance criteria waiting to be checked for a change that only GitHub can run or enforce (see "Evidence"). Nothing silently counts as passed.
