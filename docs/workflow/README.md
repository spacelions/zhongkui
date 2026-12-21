# zhongkui workflow

This folder says how work on an issue moves through zhongkui: one document for each step, and below, written once, the rules that more than one step uses. What "done" means for a pull request is in `docs/done.md`. Where a check or command is not built yet, the documents in this folder describe the plan.

## The steps

1. [Issue review](1-issue-review.md), with the reviewer's brief in [1-issue-review-brief.md](1-issue-review-brief.md).
2. [Build](2-build.md).
3. [Push and CI](3-push-and-ci.md).
4. [Pull request review](4-pr-review.md).
5. [Hand-over](5-handoff.md).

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

The CI verdict comment shows the failed check and the documents that the pull request changed. The acceptance report says whether those edits only bring statements up to date. The maintainer reads both and admin-merges. A change to any other protected file goes to the maintainer straight away, as a clarification.

Until `zk patrol` runs acceptance, the other vendor's AI, started by hand as in `docs/workflow/4-pr-review.md`, "Protected-document review", reviews each pull request and asks the acceptance report's two questions about the protected documents (see `docs/done.md`, "Ready for review").

## Fixing

- The number of fix rounds per pull request is limited. Past the limit, the pull request goes to the maintainer.
- Every round starts a fresh session. The session first reads the handoff note in the pull request description, and the notes that earlier rounds left on what they tried. When it is done, it adds its own note.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger model.
- Merge conflicts are always resolved with the stronger model.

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

Reply to every comment from a member, and to every finding in an acceptance report. Give each one exactly one of these outcomes:

- **change** it;
- **answer** a question;
- **decline** it, citing the acceptance criterion, rule, code or test;
- **move** it: report a requirements question, or draft a new issue for out-of-scope work;
- **hand it to the owner** when you are not sure.

If a member disagrees with a decline, do not argue again: hand it to the owner, and if the owner insists, do what you declined. A declined acceptance finding goes straight to the maintainer: `zk patrol` lists it in the acceptance report, so replying is all you do. Ignore comments from people who are not members.
