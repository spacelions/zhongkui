# zhongkui workflow

This folder says how work on an issue moves through zhongkui: one document for each step, and below, written once, the rules that more than one step uses. What "done" means for a pull request is in `docs/done.md`. Where a check or command is not built yet, the documents in this folder describe the plan.

## The steps

Work on an issue goes through five steps. Each step's document says when work enters the step, what happens in it, when it is done, and where the work goes back to when something goes wrong.

1. [Issue review](1-issue-review.md): the other vendor's AI reviews the draft issue until nothing must change, and the maintainer approves it. Its briefs are [1-issue-review-brief.md](1-issue-review-brief.md) and [summary-check-brief.md](summary-check-brief.md).
2. [Build](2-build.md): the coding agent writes the code and its tests, and checks them against `docs/done.md` before it pushes.
3. [Push and CI](3-push-and-ci.md): the git hooks and CI run the hard checks.
4. [Pull request review](4-pr-review.md): the other vendor's AI reviews the features first, then the code and, for a change that touches a sensitive area, the security. Its briefs are [4-pr-review-brief.md](4-pr-review-brief.md) and [4-security-review-brief.md](4-security-review-brief.md).
5. [Hand-over](5-handoff.md): the writer posts a summary, a reviewer checks it, and the maintainer merges. The summary check uses [summary-check-brief.md](summary-check-brief.md).

When something fails, the work goes back: a failed check or review goes to fixing (see "Fixing"), and a question that only the maintainer can answer becomes a clarification. Each step's "Going back" section says where.

## Who moves the work

The maintainer acts at four main points: approving an issue, answering a clarification, merging a pull request, and confirming the evidence after the merge of a change that only GitHub can run or enforce (see `docs/done.md`, "Evidence"). The maintainer may also comment, and work on the rules, at any time; neither waits for a step.

Everything else is moved by the driver. Until `zk patrol` is built (M5), the driver is the agent session that stands in for `zk`: it writes the issue draft, starts each review, posts on Linear, and moves the work from step to step by hand. Once `zk patrol` runs, it is the driver: it scans Linear for issues due for a review round, answered clarifications and maintainer comments with no reply, and GitHub for open pull requests. Picking an issue stays with the maintainer.

## One standard for done

The coding agent checks its work against `docs/done.md` before it pushes, and the pull request reviewer checks the same standard. There is no second checklist.

## Reviewers

Every review in these steps follows these rules:

- The reviewer comes from a different vendor than every agent that wrote or changed the work it reviews. A fresh session of the same model brings a new view but the same blind spots.
- The reviewer reads the material itself: the issue, its comments, the pull request, the documents and the code. Nobody hands it excerpts, and its brief never lists what the writer is worried about.
- An item is "must change" only when the reviewer can name a real failure: what would go wrong, with an example. In step 1 it may also be that the work, or a part of it, should not be done: the reviewer then says what already covers it, or why it costs more than it gives. Everything else is "could consider". The writer may decline a new edge case that is not worth handling, and says why.
- Comments are written for the maintainer, who should not need the code to follow them: plain language first, everything once in Chinese and once in English, and the technical detail only once, folded away.

## Reviewers' permissions

A reviewer only reads, plus the one outside action it is there for. The limit covers outside tools, such as Linear, GitHub and Notion, and the repository itself: a reviewer never changes the checkout or the pull request's branch. It may build, run tests and make recordings in temporary directories outside the checkout. Its one outside action is:

- issue review, and the summary check in step 1: post one comment on the issue in Linear;
- pull request review and security review: post its review on the pull request. In v1 this is a comment review, because everyone uses the maintainer's GitHub account, and GitHub does not let the author of a pull request approve it or request changes on it;
- the summary check in step 5: post one comment on the pull request;
- the terminal recording: post the comment with the video.

Every other outside write is denied. The driver sets this up in the tool's permission settings when it starts the review.

## The maintainer's comments

Every comment that an agent posts, on Linear or on GitHub, opens with a line that says who wrote it and, for a round's comments, which round. This covers the writer's replies and summaries as well as the reviewers' comments. In v1 everyone posts under the maintainer's accounts, so a comment without that line is the maintainer's.

Before each step, the driver reads the maintainer's new comments on the issue, handles each one like a review item, in one of the ways that "Handling review comments" lists, and replies under it. A coding agent still never writes to Linear (see "Asking and reporting"): it hands its reply to the driver, who posts it. Once `zk patrol` runs, it lists the issues with a maintainer comment that has no reply.

## Summaries

Steps 1 and 5 end with a summary for the maintainer, written by the writer. Every point in it links to the discussion it comes from. Then the driver starts a fresh reviewer session with [summary-check-brief.md](summary-check-brief.md). It reads the summary, the whole discussion and the current state of the work, and says whether anything in the summary is wrong, missing or played down, and whether what the summary calls changed really is. This check is not one of the review rounds. If it finds a problem, the writer fixes the summary and asks it once more. If they still disagree after that, the summary says which points the reviewer thinks are played down, and the work moves on. Steps 1 and 5 say where each summary goes.

## Security

Security is checked in five layers:

1. In step 1, the draft's risk section says whether the issue touches a sensitive area, and the reviewer checks that call. For an issue that does, the reviewer also asks whether the design has a security hole.
2. In step 4, the reviewer that checks the features first scans the actual changes against the sensitive areas and the scan rules below, and says in its review whether a security review is needed and which rule or sensitive area matched. A pull request gets a security review when the changes match a scan rule or a sensitive area, when the issue's risk section says it touches a sensitive area, or when the reviewer is unsure; the coding agent cannot decide to skip it.
3. Every review also asks whether anything is obviously unsafe.
4. When unsure, treat the change as sensitive.
5. When something is missed, add to the sensitive areas and the scan rules.

The sensitive areas, to start with: keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands.

The scan rules in v1. A change matches when it:

- changes `.github/workflows/**`, `.zhongkui/**`, `.golangci.yml`, `analyzers/**`, `.gitleaks.toml`, `.gitleaksignore`, `hk.pkl`, `flake.nix`, `flake.lock`, `go.mod` or `go.sum`;
- changes `internal/github`, `internal/git`, `internal/verdict`, `internal/nix`, `internal/config` or `internal/check/protected.go`;
- adds or changes code that uses `os/exec`, `net/http`, `os.Getenv` or `os.LookupEnv`, or that reads a token or a file the pull request supplies.

When a new package that talks to the outside world lands, it is added to the scan rules. In v1 the reviewers apply them by reading the changes; no program runs them.

## Misses

When an AI review found nothing wrong and a problem turns up later, whoever finds it puts the `miss` label on the pull request on GitHub, with a comment that says what was missed and which step should have caught it. This holds from stabilization on, and in blind review. After a few misses, the briefs, the sensitive areas or the scan rules are improved.

## Protected files

These files decide how zhongkui judges a change, so a pull request cannot change them quietly:

- the design documents: the brief, the architecture, the definition of done in `docs/done.md`, the workflow documents and the reviewers' briefs in `docs/workflow/`, the rules and `AGENTS.md`;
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

When a pull request makes a statement in a protected document out of date, the same pull request fixes that statement, whether its author noticed it or a review did, but only when the code is right. Any statement that limits what code, an agent or a reviewer may or must do is a rule. Words such as never, only, must, always, do not, no and nothing mark a rule, and everything in `docs/rules/` and `docs/workflow/`, including the reviewers' briefs, is a rule. `docs/architecture.md` and `docs/done.md` also describe the code as it is today, such as which modules exist and which `zk` does the judging, and a code pull request may fix such a statement when it made it out of date. When code breaks a rule, its author changes the code instead of the document, or stops and asks. Changing a rule needs its own documentation or rules pull request first.

The protected-files check fails as usual, and no agent is ever asked to fix that failure. When the only protected files that a code pull request changed are protected documents, `zk patrol` carries on as usual:

- acceptance runs;
- other problems get fixed;
- once everything else is ready, the issue moves to In Review.

The CI verdict comment shows the failed check and the documents that the pull request changed. The acceptance report says whether those edits only bring statements up to date. The maintainer reads both and admin-merges. In a code pull request, an unplanned change to any other protected file goes to the maintainer straight away, as a clarification.

Until `zk patrol` runs acceptance, the pull request review in `docs/workflow/4-pr-review.md` asks the acceptance report's two questions about the protected documents (see `docs/done.md`, "Ready for review").

## Fixing

- The number of fix rounds per pull request is limited. Past the limit, the pull request goes to the maintainer.
- Every round starts a fresh session. The session first reads the handoff note in the pull request description, and the notes that earlier rounds left on what they tried. When it is done, it adds its own note.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger model.
- Merge conflicts are always resolved with the stronger model.
- In step 4, a fixing round follows review round 1 or 2 when something must change, and nothing is fixed after review round 3 (see `docs/workflow/4-pr-review.md`).

## For agents that change files

These rules are for agents that change files in the repository. An agent in a role that changes no files in the repository, such as acceptance, writing or reviewing an issue, or reviewing a pull request, follows its prompt, the shared rules above, the document for its step and `docs/done.md` instead. An agent that changes files for an issue, in any step, such as a fixing round, also follows `docs/workflow/2-build.md` and `docs/workflow/3-push-and-ci.md`.

### Asking and reporting

To stop and ask, or to report something:

- in an interactive session, tell the maintainer;
- in a run with no one present, end the run and put your question or report in your result, in the format your prompt gives.

Never guess. Never write to Linear yourself: `zk` or the maintainer records what you report.

### Rules you must not work around

- Do not edit protected files on your own. If one must change, stop and ask. There is one exception: if your change makes a statement in a protected document out of date, fix that statement in the same pull request, whether you noticed it or a review did, but only when the code is right. If your code breaks a rule, change the code, or stop and ask. `docs/workflow/README.md`, "Keeping documents current", says what counts as a rule.
- Do not add `//nolint` or a similar suppression. Do not put a generated-code marker, such as a `// Code generated ... DO NOT EDIT.` line, in a Go file you wrote: tools skip checks on a file that has one. If a rule seems wrong, stop and ask.
- Follow `docs/done.md`, "Test rules".

The rules under "Never do these" in `AGENTS.md` also apply.

### Writing

- Do not wrap Markdown or pull request text: write each paragraph or list item on one line.

### Command-line tools

In your own shell, prefer `fd`, `rg`, `eza`, `bat` and `sd` over `find`, `grep`, `ls`, `cat` and `sed`. Code and tests must not depend on `fd`, `rg`, `eza`, `bat` or `sd`.

### Handling review comments

A member is anyone with write access to the repository. The owner is the person who picked the issue; in v1, that is the maintainer.

Reply to every comment from a member, and to every finding of a step 4 reviewer: the pull request review and the security review. Give each one exactly one of these outcomes:

- **change** it;
- **answer** a question;
- **decline** it, citing the acceptance criterion, rule, code or test;
- **move** it: report a requirements question, or draft a new issue for out-of-scope work;
- **hand it to the owner** when you are not sure.

If a member disagrees with a decline, do not argue again: hand it to the owner, and if the owner insists, do what you declined. A step 4 reviewer that answers a decline is not a member disagreeing: follow `docs/workflow/4-pr-review.md`, "Work", item 4, and what is still disputed after the rounds goes into the summary for the maintainer. Ignore comments from people who are not members.
