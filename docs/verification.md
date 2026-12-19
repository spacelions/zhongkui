# zhongkui verification

This document says what "done" means for a pull request to zhongkui, and why.
Commands, thresholds and lists that a program reads live in `zhongkui.toml`;
this document explains them and does not repeat their values.

## Done

A pull request is done when all of these hold:

1. **Both zhongkui checks are green.** One covers protected files. The other
   covers every other hard check below.
2. **Every acceptance criterion has an end-to-end test.** Each test names the
   criterion it proves, and the results belong to the latest commit. Unit
   tests count toward coverage but are not evidence for a criterion.
3. **A bug fix proves the bug.** When the linked Linear issue has the Bug
   label, the end-to-end test for the fix must run and fail on the old
   program, then pass on the new one. A build failure on the old program does
   not count.
4. **No new rule violations.** golangci-lint and the custom analyzers report
   nothing beyond the baseline.
5. **Coverage stays at or above the threshold.**
6. **The security scanners pass.** Secrets scanning and dependency
   vulnerability checks are declared commands like any other. New
   dependencies are listed in the report.
7. **The acceptance report for the latest commit is posted, and its findings
   are handled.** Documentation-only changes skip acceptance.

A pull request without a linked issue gets every check except behavior: its
report says behavior was not verified. Acceptance criteria written in a pull
request description do not count, because the coding agent wrote them.

## Highlighted, not failed

The report lists these under "needs your eyes" at the top. They need judgment,
so they never fail a check on their own:

- files changed outside the issue's expected modules;
- edits to existing end-to-end tests;
- skips, sleeps and retries newly added to tests, and deleted tests;
- new `//nolint` comments and similar suppressions, always with their reason;
- acceptance criteria edited in Linear after the issue was picked;
- acceptance findings the fix agent declined;
- merge conflicts that were resolved.

Blocking on judgment calls would push agents to work around the checks.
Highlighting them keeps the maintainer's attention where it is needed.

## Protected files

These files decide how zhongkui judges a change:

- the documents: `docs/brief.md`, `docs/architecture.md`,
  `docs/verification.md`, `docs/rules/` and `AGENTS.md`;
- the configuration: `zhongkui.toml`, `.golangci.yml`, `analyzers/`, the CI
  workflows and the baseline.

Any pull request that changes one fails the protected-files check and needs
the maintainer's admin merge. Planned changes go in their own pull request: a
documentation pull request from a design discussion, or a rules pull request
from `zk rules`. A pull request that changes rule files also gets its new
rules validated: the configuration loads, the analyzers' own tests pass, and
the report shows how many new violations the rules would add to the baseline.

Checks always read rules, configuration and the baseline from the base
branch, so a pull request cannot loosen the rules it is judged by.

## Evidence

zhongkui is a command-line program, so its evidence is testscript files in
`e2e/`. Each one runs the compiled `zk` in a temporary directory and records
the commands, their output and their exit codes. That transcript is the
evidence, and the same file runs in CI.

- **Offline** tests are the default and involve nothing outside the machine.
- **Live** tests, behind the `live` build tag, cover everything that talks to
  GitHub or Linear. They run against a real test GitHub organization and a
  real test Linear workspace, never against fakes.
- **Local-only** tests are tagged and run only on the maintainer's machine.
  The report marks them "verified locally only".

Real `claude` calls happen only in smoke tests behind a manual tag. Every
other test uses a fake `claude` on `PATH`.

## Environment

Every declared command runs inside the project's Nix flake, pinned by
`flake.lock`, so a laptop and CI use the same tools. A command that did not run
inside the flake is reported as not verified.

## Test rules

- Do not add skips, sleeps or retries to make a test pass.
- When a flaky test has no root cause, delete it and give the reason in the
  pull request.

Both show up as highlights, so the maintainer sees them.

## Fixing

- Fix rounds per pull request are capped; past the cap the pull request goes
  to the maintainer.
- The first round uses the cheaper model. If the same problem is still there
  after a round, the next round uses the stronger one.
- Merge conflicts are always resolved with the stronger model.

## Not verified

Every report lists what it could not verify: a command that did not run, live
tests that were skipped, a check that errored. Nothing silently counts as
passed.
