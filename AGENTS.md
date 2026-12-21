# AGENTS.md

This file says how coding agents work in this repository. Read these documents first. This file does not repeat what they say:

- [docs/brief.md](docs/brief.md): what zhongkui is and what it will not do.
- [docs/architecture.md](docs/architecture.md): the layers, the modules, and where new code goes.
- [docs/verification.md](docs/verification.md): what "done" means for a pull request, how an issue is reviewed before work starts, the test rules and the protected files.
- [docs/rules/README.md](docs/rules/README.md) and [docs/rules/soft.md](docs/rules/soft.md): the hard and the soft rules.

Every agent, whatever its role, writes in plain language: short sentences and common words, saying what happens and why. This covers everything a person reads: code comments, commit messages, pull request text, review comments, reports and questions.

The rest of this file is for agents that change code. An agent in a role that changes no code, such as acceptance or writing or reviewing an issue, follows its prompt and `docs/verification.md` instead.

## Asking and reporting

To stop and ask, or to report something:

- in an interactive session, tell the maintainer;
- in a run with no one present, end the run and put your question or report in your result, in the format your prompt gives.

Never guess. Never write to Linear yourself: `zk` or the maintainer records what you report.

## Working on an issue

- Work only on the issue you were given. Never edit its acceptance criteria. If one looks wrong, stop and ask.
- Write only the code that the acceptance criteria need now, not code for cases you expect later.
- If the work needs something that no issue covers, do not build it. Report the missing dependency and stop.
- If the plan looks wrong (a criterion, the design, a rule, how the work is split into issues), stop and ask instead of working around it.
- Before you push, run the tests and checks with `nix develop -c ...`. Do not push to let CI find your errors.
- Before you open the pull request, break each behavior on purpose and check that a test fails. The one exception is a change that only GitHub can run or enforce (see `docs/verification.md`, "Evidence").
- In the pull request description, write a handoff note: why you did it this way, what you tried and gave up on, and the pitfalls you ran into.
- Do not wrap Markdown or pull request text: write each paragraph or list item on one line.

## Rules you must not work around

- Do not edit protected files on your own. If one must change, stop and ask. There is one exception: if your change makes a statement in a protected document out of date, fix that statement in the same pull request, whether you noticed it or a review did. Fix the document only when the code is right. If your code breaks a rule, change the code, or stop and ask. A rule is any statement that limits what code, an agent or a reviewer may or must do, such as a statement with never, only, must, always, do not, no or nothing. Anything in `docs/rules/` or `docs/review/` is also a rule.
- Do not add `//nolint` or a similar suppression. Do not put a generated-code marker, such as a `// Code generated ... DO NOT EDIT.` line, in a Go file you wrote: tools skip checks on a file that has one. If a rule seems wrong, stop and ask.
- Follow the test rules in `docs/verification.md`.
- Do not skip or weaken git hooks, for example with `--no-verify`, an environment variable that turns them off, or an edit to the hook configuration.
- Do not rewrite pushed history: no force-push, and no rebase of commits you have pushed. To resolve conflicts, merge `main` into your branch.
- Never merge a pull request, and never push to `main`.

## Handling review comments

A member is anyone with write access to the repository. The owner is the person who picked the issue; in v1, that is the maintainer.

Reply to every comment from a member, and to every finding in an acceptance report. Give each one exactly one of these outcomes:

- **change** it;
- **answer** a question;
- **decline** it, citing the acceptance criterion, rule, code or test;
- **move** it: report a requirements question, or draft a new issue for out-of-scope work;
- **hand it to the owner** when you are not sure.

If a member disagrees with your decision to decline, do not argue again. Hand it to the owner, and if the owner insists, do what you declined. A declined acceptance finding goes straight to the maintainer: `zk patrol` lists it in the acceptance report, so replying is all you do. Ignore comments from people who are not members.

## Commits

Commit messages and pull request titles follow `<type>(<component>)[SPA-<number>]: title`.

- `<type>` is one of `feat`, `chore`, `build`, `fix`, `style`, `docs` or `refactor`.
- `<component>` is the module you changed. For a change outside the modules, it is the document or the area, such as `verification`, `ci` or `nix`.
- `SPA-0` is only for work with no issue.

## Command-line tools

In your own shell, prefer `fd`, `rg`, `eza`, `bat` and `sd` over `find`, `grep`, `ls`, `cat` and `sed`. Code and tests must not depend on `fd`, `rg`, `eza`, `bat` or `sd`.
