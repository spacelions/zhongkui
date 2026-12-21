# zhongkui verification

This document says what "done" means for a pull request to zhongkui, and why. Commands, thresholds and path lists that a program reads live in `.zhongkui/config.toml`; this document explains them and does not repeat them.

## Done

Done has two parts: hard checks that CI runs, and readiness that `zk patrol` confirms before asking for review.

### Hard checks in CI

CI runs these on every push and never waits for anything that runs locally. Two zhongkui checks report them: one for protected files, one for everything else.

1. **Every acceptance criterion has an end-to-end test.** Each test names the criterion it proves, and the results belong to the latest commit. Unit tests count toward coverage but are not evidence for a criterion.
2. **A bug fix proves the bug.** When the linked Linear issue has the Bug label, its tests must fail on the old program and pass on the new one (see "Bug-fix tests").
3. **No new rule violations.** golangci-lint and the custom analyzers report nothing beyond the baseline.
4. **Coverage stays at or above the threshold.** Coverage counts statements run by `go test` and by the end-to-end tests: CI builds `zk` with coverage turned on for the end-to-end runs and merges the results. Two numbers must meet the threshold: the whole repository's, and that of the code this pull request adds or changes, so untested new code cannot hide behind the total. Lines that are not statements, such as comments and type declarations, do not count. A few packages that only wire things together or only help tests are left out; `.zhongkui/config.toml` lists them.
5. **The security scanners pass.** Secrets scanning and dependency vulnerability checks are declared commands like any other. New dependencies are listed in the report.
6. **No protected file changed** (see "Protected files").

Documentation-only changes change no behavior, so they skip checks 1 and 2, just as they skip acceptance.

### Ready for review

`zk patrol` moves an issue to In Review only when, beyond the hard checks (with one exception for the protected-files check, below):

- the local-only end-to-end tests pass;
- the acceptance report and the terminal recording for the latest commit are posted (see "Terminal recording"), and the report's findings are handled, except for documentation-only changes, which skip acceptance;
- no clarification is waiting for an answer;
- every comment has been handled.

CI never checks these, so it never waits for the maintainer's machine. The exception: a failing protected-files check never holds up a code pull request whose only protected changes are to protected documents (see "Keeping documents current").

The acceptance report answers two kinds of question: whether the tests fully check each acceptance criterion, and whether the structure holds. Both kinds draw on the soft rules in `docs/rules/soft.md`. The structure questions also ask whether the change made any statement in the protected documents out of date, and whether its edits to those documents only bring statements up to date without changing a rule.

A pull request without a linked issue gets every check except behavior: its report says behavior was not verified. Acceptance criteria written in a pull request description do not count, because the coding agent wrote them.

## Protected-document review

A pull request that changes a protected document goes through rounds of AI review before the maintainer looks at it. These documents set the rules for every later pull request, so a mistake in them spreads. A code pull request that only fixes a statement it made out of date (see "Keeping documents current") needs no extra rounds: its own review covers the fix.

In v1 this is done by hand, and `zk` does not run it: the maintainer, or the writer at the maintainer's request, starts the other vendor's AI as the reviewer. Few protected-document pull requests are left after the first documents, and doing it by hand lets the maintainer see every reply, including what each side gave up.

- **Each round:** the reviewer comments; the writer handles every comment by changing the document, answering, declining with a reason, or passing it to the maintainer, and replies; the reviewer then checks the changes and the replies.
- **Stop** after 3 rounds, or when the reviewer has nothing left that must change.
- **The reviewer comes from a different vendor than the writer.** A fresh session of the same model brings a new view but the same blind spots.
- **The reviewer's brief** says what to review and gives the background. It never lists what the writer is worried about, so it does not steer the review.
- **The reviewer posts its own review** on the pull request, so the writer cannot change or leave out what it found.
- **The maintainer gets a summary:** what changed, what did not and why, and what is left to decide.

## Highlighted, not failed

These need judgment, so they never fail a check on their own. Each report lists its own under "needs your eyes" at the top.

The CI verdict comment lists:

- files changed outside the issue's expected modules;
- edits to existing end-to-end tests;
- skips, sleeps and retries newly added to tests, and deleted tests;
- new `//nolint` comments and similar suppressions, always with their reason;
- Go files containing the text `DO NOT EDIT`, new or changed: every generated-code marker contains it, and tools skip checks on a file with a marker (see `docs/rules/README.md`). The maintainer confirms that each file really is generated, or only mentions the text, before merging;
- acceptance criteria edited in Linear after the issue was picked.

The local acceptance report lists:

- acceptance findings the fix agent declined;
- merge conflicts that were resolved.

Blocking on judgment calls would push agents to work around the checks. Highlighting them keeps the maintainer's attention where it is needed.

## Protected files

These files decide how zhongkui judges a change, so a pull request cannot quietly change them:

- the design documents: the brief, the architecture, this document, the rules and `AGENTS.md`;
- zk's own files in `.zhongkui/`: the project configuration and the baseline;
- the rule configuration and the custom analyzers;
- the secrets scanner's configuration and ignore list, either of which can turn its rules off;
- the environment: the Nix flake and its lock file;
- the CI workflows.

The exact paths are listed in `.zhongkui/config.toml`.

Any pull request that changes one fails the protected-files check and needs the maintainer's admin merge. Planned changes go in their own pull request: a documentation pull request from a design discussion, or a rules pull request from `zk rules`. The one exception is a protected document that the pull request itself made out of date (see "Keeping documents current"). A pull request that changes rule files is also checked against its own new rules: the configuration loads, the analyzers' own tests pass, and running the new rules over the whole repository finds no violation beyond the pull request's own baseline. The report shows how many baseline entries it adds and removes.

Checks always read rules, configuration and the baseline from the base branch, so a pull request cannot loosen the rules it is judged by.

## Keeping documents current

The protected documents are the design documents listed under "Protected files". They hold rules and the map: which modules exist, what each one owns and where the reference implementations are. Details that change with the code live in package doc comments (see `docs/architecture.md`), so the pull request that changes the code updates them too.

When a pull request makes a statement in a protected document out of date, the same pull request fixes it, whether its author or a review noticed. The document is fixed only when the code is right. Any statement that limits what code may or must do is a rule: words such as never, only, must, always, do not, no and nothing mark one, and everything in `docs/rules/` is one. Code that breaks a rule is changed instead, or its author stops and asks; changing a rule needs its own documentation or rules pull request first.

The protected-files check fails as usual, and no agent is ever asked to fix that failure. When the only protected files a code pull request changed are protected documents, `zk patrol` carries on as usual: acceptance runs, other problems get fixed, and once everything else is ready the issue moves to In Review. The CI verdict comment shows the failed check and the documents it changed, and the acceptance report says whether those edits only bring statements up to date. The maintainer reads them and admin-merges. A change to any other protected file goes to the maintainer straight away, as a clarification.

Until `zk patrol` runs acceptance, the other vendor's AI reviews each pull request, started by hand as in "Protected-document review". That review asks whether the pull request made any statement in these documents out of date, and whether its edits to them only bring statements up to date. After that, the acceptance report asks.

## Baseline

The baseline, `.zhongkui/baseline.toml`, lists the violations that already existed when a rule was added. Each entry records a file, a rule and how many violations of that rule the file has, never line numbers. A check fails when a file has more violations of a rule than its entry allows, so moving code around inside a file breaks nothing.

- A rules pull request that adds a rule includes that rule's baseline entries in the same pull request, so the main branch stays green once it is merged.
- Other pull requests never edit the baseline. When one fixes listed violations, an entry allows more than the file still has, and the next rules pull request lowers it.
- So the baseline grows only together with a new rule.

## Bug-fix tests

For an issue with the Bug label, CI builds `zk` from the base commit. It then runs the testscript files that the pull request adds or changes and that name the issue's criteria against that old `zk`, using the pull request's own test runner. At least one must fail by its own checks; a build failure does not count. All of them must pass against the pull request's `zk`.

Offline and live tests do this in CI. Local-only tests do it in `zk patrol`, and the report marks the result "verified locally only".

## Evidence

zhongkui is a command-line program, so its evidence is testscript files in `e2e/`. Each one runs the compiled `zk` in a temporary directory and records the commands, their output and their exit codes. That transcript is the evidence, and the same file runs in CI.

- **Offline** tests are the default and involve nothing outside the machine.
- **Live** tests, behind the `live` build tag, cover everything that talks to GitHub or Linear. They run against a real test GitHub organization and a real test Linear workspace, never against fakes. Their credentials reach only that organization and workspace, never a real repository or issue. Each run uses names with a random prefix and cleans up after itself, and a scheduled job deletes anything left behind by a run that died before cleaning up. CI runs them on every pull request from this repository. It skips them, and lists them as not verified, on pull requests from forks, which get no test credentials, and on documentation-only changes. There is no test organization yet. Until there is, offline tests run the code that talks to GitHub against a local fake server, which records each request so that a test can compare it whole; whether GitHub accepts what zk sends shows when CI's verdict job posts on real pull requests.
- **Local-only** tests are tagged and run only on the maintainer's machine. The report marks them "verified locally only".

Real `claude` and `agy` calls happen only in smoke tests behind a manual tag. Every other test uses fake `claude` and `agy` binaries on `PATH`.

## Terminal recording

Acceptance also records the acceptance criteria for the maintainer: the acceptance review runs the `zk` built from the pull request's latest commit, shows each criterion in turn, records the session with VHS from the flake's `record` shell, and attaches the video to the pull request in a comment, so the maintainer can watch the behavior instead of trying it by hand. The recording is not evidence; the testscript files are. It shows no secrets or personal data.

## Environment

Every declared command runs inside the project's Nix flake, pinned by `flake.lock`, so a laptop and CI use the same tools. A command that did not run inside the flake is reported as not verified.

## Which `zk` does the judging

zhongkui's own pull requests are judged by the `zk` already merged on the main branch. CI builds `zk` from main and runs it against the pull request, never the version the pull request is changing, so a pull request cannot change its own judge. A new check takes effect on the next pull request after it merges, without waiting for a release; releases are only for other projects.

Until the smallest hard checks are on main (reading `.zhongkui/config.toml`, running the declared commands, checking protected files and posting check results as the App), CI runs the existing tools directly: golangci-lint, `go build`, `go test` with coverage, gitleaks and govulncheck. The maintainer reads every line of those first pull requests. After the switch, CI still runs `go test` with coverage directly, until `zk` checks coverage.

## Test rules

- Do not add skips, sleeps or retries to make a test pass.
- Agents never delete a failing or flaky test to get green. When they cannot find the root cause, they stop and ask. Only the maintainer decides to delete a test, for example when an acceptance criterion changed.

Both show up as highlights, so the maintainer sees them.

A test that runs git must not inherit the variables that `git rev-parse --local-env-vars` lists. A git hook exports some of them, such as `GIT_DIR`, and they would point the test's git at the repository being pushed. Go tests unset them first; testscript scripts never inherit them.

## Fixing

- Fix rounds per pull request are capped; past the cap the pull request goes to the maintainer.
- Every round starts a fresh session. It first reads the handoff note in the pull request description and the earlier rounds' notes on what was tried, and it adds its own note when it is done.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger one.
- Merge conflicts are always resolved with the stronger model.

## Not verified

Every report lists what it could not verify: a command that did not run, live tests that were skipped, a check that errored. Nothing silently counts as passed.
