# zhongkui verification

This document says what "done" means for a pull request to zhongkui, how an issue is reviewed before work on it starts, and why. The commands, thresholds and path lists that a program reads are in `.zhongkui/config.toml`; this document explains them but does not repeat them. Where a check or command is not built yet, this document describes the plan. The workflows in `.github/workflows/` show what CI runs today, and "Which `zk` does the judging" explains how CI moves to `zk`.

## Done

Done has two parts: the hard checks, which CI runs, and readiness, which `zk patrol` confirms before it asks for review. A change that only GitHub can run or enforce has one more step: after it takes effect, its acceptance criteria are checked on real pull requests, and the maintainer confirms the evidence (see "Evidence").

### Hard checks in CI

CI runs these checks on every push to a pull request. It never waits for anything that runs locally. zhongkui reports them in two check results: one for protected files, and one for everything else.

1. **Every acceptance criterion has an end-to-end test.** The one exception is a change that only GitHub can run or enforce (see "Evidence"). Each test names the criterion it proves, and the test results come from the latest commit. Unit tests count toward coverage, but they are not evidence for a criterion.
2. **A bug fix proves the bug.** When the linked Linear issue has the Bug label, at least one of the tests for the issue's criteria must fail on the old program, and all of them must pass on the new one (see "Bug-fix tests"). The same exception applies.
3. **No new rule violations.** golangci-lint and the custom analyzers report nothing beyond the baseline (see "Baseline").
4. **Coverage stays at or above the threshold.** Coverage counts the statements that `go test` and the end-to-end tests run. For the end-to-end runs, CI builds `zk` with coverage turned on and merges the results. Two numbers must meet the threshold: the coverage of the whole repository, and the coverage of the code that this pull request adds or changes, so that untested new code cannot hide behind the total. Lines that are not statements, such as comments and type declarations, do not count. A few packages that only wire things together or only help tests are left out, and `.zhongkui/config.toml` lists them.
5. **The declared commands pass.** Building, the tests and the security scanners (secrets scanning and the checks for vulnerable dependencies) are commands declared in `.zhongkui/config.toml`, and each must pass.
6. **No protected file changed** (see "Protected files").

A documentation-only change changes no behavior, so it skips checks 1 and 2, and acceptance (the review by the acceptance agent).

### Ready for review

`zk patrol` moves an issue to In Review only when the hard checks pass (with one exception for the protected-files check, described below), and also:

- the local-only end-to-end tests pass (see "Evidence");
- the acceptance report and the terminal recording for the latest commit are posted (see "Terminal recording"), and every finding in the report is handled. Documentation-only changes skip all of this, because they skip acceptance;
- no clarification is waiting for an answer;
- every comment from a member (anyone with write access to the repository) has been handled.

CI never checks these, so it never waits for the maintainer's machine.

The exception: a failing protected-files check never holds up a code pull request when the only protected files it changes are protected documents (see "Keeping documents current").

The acceptance report answers two kinds of question: whether the tests fully check each acceptance criterion, and whether the structure stayed on track. Both kinds use the soft rules in `docs/rules/soft.md`. The structure questions also ask two things about the protected documents: whether the change made any statement in them out of date, and whether its edits to them only bring statements up to date without changing a rule.

A pull request without a linked issue gets every check except the ones about behavior. Its report says that behavior was not verified. Acceptance criteria written in a pull request description do not count, because the coding agent wrote them.

## Issue review

Before the maintainer approves an issue, the other vendor's AI reviews it. A mistake in an acceptance criterion carries into the code, the tests and every review after them, so the issue is the cheapest place to catch it. Every issue is reviewed, whatever its size: size does not show risk, and a small issue takes one short round.

In v1 the review is started by hand, and `zk` does not run it. The writer, who wrote the draft, starts each round as a fresh session of the reviewer, in a clean checkout of the latest main branch, with the brief in `docs/review/issue-review.md`. As in "Protected-document review", the reviewer comes from a different vendor than the writer, and its brief never lists what the writer is worried about. The reviewer reads the issue, its comments, the issues related to it (such as those it blocks), the PRD, the repository's documents and the code itself; nobody hands it excerpts. The writer's doubts go into the draft itself, as open questions that everyone can see, and the reviewer gives its view on each. The draft starts with a notice that says it is a draft, and which version.

The reviewer checks that:

1. the draft agrees with the PRD, the milestone and the repository's documents;
2. each acceptance criterion is exact enough to become a test, and what the draft says matches what the program really does, such as its output, order and exit codes;
3. no code that is wrong can pass every criterion. This matters most;
4. every behavior the draft describes has a criterion, and the draft asks for no behavior, and no code for later issues, that no criterion needs;
5. the design fits the architecture, and any notes for the coding agent point it the right way;
6. the issues that come after it get what they need from it.

When a criterion cannot become an end-to-end test that CI runs, it is one of four cases. A vague one is rewritten as something you can observe, such as an output or an exit code, and then becomes such a test. A change that only GitHub can run or enforce is checked after it takes effect (see "Evidence"). A behavior that only runs on the maintainer's machine gets a local-only end-to-end test. A judgment call is not a criterion: it becomes a soft rule, or an item under "needs your eyes".

The review happens on the Linear issue, where the maintainer can read it. In v1 the writer, the reviewer and the maintainer all post under the same Linear account, so every comment from the writer or the reviewer opens with a line that says who wrote it and, for a round's comments, which round.

- **Each round:** the reviewer posts one new comment on the issue. It opens with the round and the verdict, and from round 2 on says which points from the last round are settled. Then it lists what must change and what could: each item says, in plain language, what the problem is, an example of what would go wrong, and what to change, and the technical detail follows, folded away. Last, it gives its choice and reason on each open question in the draft; from round 2 on, only on new, changed or still disputed ones. The writer replies in that comment's thread, handles every item in one of the four ways that "Protected-document review" lists, folds its technical detail away in the same way, and puts the new draft in the issue description. The next round checks what changed and the writer's replies.
- **Stop** after 3 rounds, or when the reviewer has nothing left that must change. The writer still replies to the last round and applies what it accepts, then starts no new round. Points still in dispute go into the summary, with each side's reasons.
- **Plain language both ways.** The comments are written for the maintainer, who should not need the code to follow them. Every comment, the writer's as well as the reviewer's, says everything once in Chinese and once in English, and gives the technical detail only once.
- **The maintainer gets a summary:** a new comment on the issue from the writer, in plain language, about one screen in Chinese and one in English. It says what the issue does, what the review changed, what it did not change and why, and what is left to decide, each with a recommendation.

The issue's status shows who has to act. Until the maintainer approves, the writer moves it: it is Spec Review while the writer and the reviewer go back and forth, and Awaiting Approval once the summary is posted. When they cannot go on without the maintainer's answer, it is Needs Clarification until the maintainer answers, and then goes back to Spec Review. The maintainer approves an issue by moving it to Todo; no agent ever does. After approval, the writer removes the draft notice and the open questions, writes in the options the maintainer chose, and changes nothing else. If a chosen option, or any later edit before the issue is picked, changes a criterion in a way the review did not cover, the writer puts the draft notice back and moves the issue back to Spec Review. Once the issue is picked, only the maintainer changes its criteria, for example as the answer to a clarification, and the change is highlighted (see "Highlighted, not failed").

## Protected-document review

A pull request that changes a protected document goes through rounds of AI review before the maintainer looks at it. These documents set the rules for every later pull request, so a mistake in them spreads. A code pull request that only fixes a statement it made out of date (see "Keeping documents current") needs no extra rounds, because its own review covers the fix.

In v1 this review is done by hand, and `zk` does not run it. The maintainer starts the other vendor's AI as the reviewer, or asks the writer (the agent that wrote the pull request) to start it. It is done by hand for two reasons: after the first documents, few pull requests that change protected documents are left, and doing it by hand lets the maintainer see every reply, including the points that each side gave up.

- **Each round:** the reviewer comments. The writer replies to every comment and handles it in one of these four ways: changing the document, answering, declining with a reason, or passing it to the maintainer. Then the reviewer checks the changes and the replies.
- **Stop** after 3 rounds, or when the reviewer has nothing left that must change. The writer still replies to the last round and applies what it accepts, then starts no new round.
- **The reviewer comes from a different vendor than the writer.** A fresh session of the same model brings a new view but the same blind spots.
- **The reviewer's brief** says what to review and gives the background. It never lists what the writer is worried about, so it does not steer the review.
- **The reviewer posts its own review** on the pull request, so the writer cannot change or leave out what the reviewer found.
- **The maintainer gets a summary:** what changed, what did not change and why, and what is left to decide.

## Highlighted, not failed

The items below need judgment, so they never fail a check on their own. Each report lists its own items at the top, under "needs your eyes".

The CI verdict comment lists:

- files changed outside the modules that the issue expects to touch (the issue lists them);
- edits to existing end-to-end tests;
- new skips, sleeps and retries in tests, and deleted tests;
- new `//nolint` comments and similar suppressions, always with their reason;
- new dependencies;
- new or changed Go files that contain the text `DO NOT EDIT`. Every generated-code marker contains this text, and tools skip checks on a file with a marker (see `docs/rules/README.md`). Before merging, the maintainer confirms, for each file, that it really is generated or that it only mentions the text;
- acceptance criteria edited in Linear after the issue was picked.

The local acceptance report lists:

- acceptance findings that the fix agent declined;
- merge conflicts that were resolved.

Blocking a pull request on judgment calls would push agents to work around the checks. Highlighting these items keeps the maintainer's attention where it is needed.

## Protected files

These files decide how zhongkui judges a change, so a pull request cannot change them quietly:

- the design documents: the brief, the architecture, this document, the rules, the reviewers' briefs in `docs/review/` and `AGENTS.md`;
- zk's own files in `.zhongkui/`: the project configuration and the baseline;
- the rule configuration and the custom analyzers;
- the secrets scanner's configuration and its ignore list, because either one can turn the scanner's rules off;
- the environment: the Nix flake and its lock file;
- the CI workflows.

`.zhongkui/config.toml` lists the exact paths.

Any pull request that changes one of these files fails the protected-files check and needs the maintainer's admin merge. Planned changes to these files go in a pull request of their own, never in a code pull request: for example, a documentation pull request from a design discussion, or a rules pull request from `zk rules`. The one exception is a protected document that the pull request itself made out of date (see "Keeping documents current").

A pull request that changes rule files is also checked against its own new rules:

- the configuration loads;
- the analyzers' own tests pass;
- running the new rules over the whole repository finds no violation beyond the pull request's own baseline.

The verdict comment shows how many baseline entries the pull request adds and removes.

Checks always read the rules, the configuration and the baseline from the base branch, the branch that the pull request will merge into, so a pull request cannot loosen the rules it is judged by.

## Keeping documents current

The protected documents are the design documents listed under "Protected files". They hold rules, and the map of the code: which modules exist, what each module owns, and where the reference implementations are. Details that change with the code live in package doc comments, so the pull request that changes the code updates those comments too (see `docs/architecture.md`, "Package comments").

When a pull request makes a statement in a protected document out of date, the same pull request fixes that statement, whether its author noticed it or a review did, but only when the code is right. Any statement that limits what code, an agent or a reviewer may or must do is a rule. Words such as never, only, must, always, do not, no and nothing mark a rule, and everything in `docs/rules/` and `docs/review/` is a rule. When code breaks a rule, its author changes the code instead of the document, or stops and asks. Changing a rule needs its own documentation or rules pull request first.

The protected-files check fails as usual, and no agent is ever asked to fix that failure. When the only protected files that a code pull request changed are protected documents, `zk patrol` carries on as usual:

- acceptance runs;
- other problems get fixed;
- once everything else is ready, the issue moves to In Review.

The CI verdict comment shows the failed check and the documents that the pull request changed. The acceptance report says whether those edits only bring statements up to date. The maintainer reads both and admin-merges. A change to any other protected file goes to the maintainer straight away, as a clarification.

Until `zk patrol` runs acceptance, the other vendor's AI, started by hand as in "Protected-document review", reviews each pull request and asks the acceptance report's two questions about the protected documents (see "Ready for review").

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

zhongkui is a command-line program, so the evidence for its acceptance criteria is testscript files in `e2e/`, with one exception, described at the end of this section. Each file runs the compiled `zk` in a temporary directory and records the commands, their output and their exit codes. That transcript is the evidence, and the same file runs in CI.

- **Offline** tests are the default and involve nothing outside the machine.
- **Live** tests run only when the `live` build tag is set. They cover everything that talks to GitHub or Linear. They run against a real test GitHub organization and a real test Linear workspace, never against fakes. Their credentials reach only that organization and that workspace, never a real repository or issue. Each run uses names with a random prefix and cleans up after itself. A scheduled CI job deletes anything left behind by a run that died before it could clean up. CI runs live tests on every pull request from this repository. It skips them, and lists them as not verified, in two cases: pull requests from forks, which get no test credentials, and documentation-only changes. There is no test GitHub organization yet. Until there is one, offline tests run the code that talks to GitHub against a local fake server that records each request.
- **Local-only** tests are tagged, and they run only on the maintainer's machine. The report marks them "verified locally only".

Real calls to `claude` and `agy` happen only in smoke tests, which run only when their tag is set by hand. Every other test uses fake `claude` and `agy` binaries on `PATH`.

There is one exception: a change that only GitHub can run or enforce. It covers only CI workflows, repository settings and rulesets, because testscript cannot run or enforce them. Code in `zk` never counts as such a change, even code that runs in CI, writes workflows or talks to GitHub, because testscript can run that code.

- **Before the change takes effect**, when the change has a pull request in this repository, CI skips checks 1 and 2 and lists its acceptance criteria as not verified. A workflow is a protected file, so the maintainer reviews its pull request and admin-merges it.
- **After the change takes effect**, each acceptance criterion is checked on real pull requests.
- **Evidence:** each criterion needs a link to the check result, workflow run or pull request that proves it, with the criterion named next to the link. The links go on the pull request that made the change. When there is no pull request, the maintainer posts them on the Linear issue. The maintainer confirms that the links prove every criterion. Until then, the change is not done.

## Terminal recording

Acceptance also makes a terminal recording of the acceptance criteria, so the maintainer can watch the behavior instead of trying it by hand. The acceptance review:

- runs the `zk` built from the pull request's latest commit;
- shows each criterion in turn;
- records the session with VHS, from the flake's `record` shell;
- attaches the video to the pull request in a comment.

The recording is not evidence; the testscript files are. The recording shows no secrets or personal data.

## Environment

Every declared command runs inside the project's Nix flake, pinned by `flake.lock`. So a laptop and CI use the same tools. A command that did not run inside the flake is reported as not verified.

## Which `zk` does the judging

The `zk` already merged on the main branch judges zhongkui's own pull requests. CI builds `zk` from main and runs it against the pull request. It never runs the version that the pull request is changing, so a pull request cannot change its own judge. A new check takes effect on the next pull request after it is merged, without waiting for a release. Releases are only for other projects.

On main today, `zk verify` reads `.zhongkui/config.toml`, runs the declared commands and checks protected files, and `zk verdict` posts the protected-files check as the zhongkui GitHub App. CI's verdict job, in `.github/workflows/verdict.yml`, builds `zk` from main to do that. Until `zk verdict` also posts the second check result and the verdict comment, and CI's other jobs switch to `zk`, CI runs the existing tools directly: golangci-lint, `go build`, `go test` with coverage, gitleaks and govulncheck. The maintainer reads every line of the pull requests made until then. After the switch to `zk`, CI still runs `go test` with coverage directly, until `zk` checks coverage.

## Test rules

- Do not add skips, sleeps or retries to make a test pass.
- Agents never delete a failing or flaky test to make the checks pass. When they cannot find the root cause, they stop and ask. Only the maintainer decides to delete a test, for example when an acceptance criterion changed.

Both kinds of change show up as highlights (see "Highlighted, not failed"), so the maintainer sees them.

A test that runs git must not inherit the environment variables that `git rev-parse --local-env-vars` lists. A git hook exports some of them, such as `GIT_DIR`, and they would point the test's git at the repository being pushed. Go tests unset them first, and testscript scripts never inherit them.

## Fixing

- The number of fix rounds per pull request is limited. Past the limit, the pull request goes to the maintainer.
- Every round starts a fresh session. The session first reads the handoff note in the pull request description, and the notes that earlier rounds left on what they tried. When it is done, it adds its own note.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger model.
- Merge conflicts are always resolved with the stronger model.

## Not verified

Every report lists what it could not verify: a command that did not run, live tests that were skipped, a check that hit an error, or acceptance criteria waiting to be checked for a change that only GitHub can run or enforce (see "Evidence"). Nothing silently counts as passed.
