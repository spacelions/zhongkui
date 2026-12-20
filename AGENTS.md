# AGENTS.md

How coding agents work in this repository. Read these first; this file does
not repeat them:

- [docs/brief.md](docs/brief.md): what zhongkui is and what it will not do.
- [docs/architecture.md](docs/architecture.md): the layers, the modules, and
  where new code goes.
- [docs/verification.md](docs/verification.md): what "done" means for a pull
  request, including the test rules and the protected files.
- [docs/rules/README.md](docs/rules/README.md) and
  [docs/rules/soft.md](docs/rules/soft.md): the hard and the soft rules.

The rest is for agents that change code. A read-only role, such as
acceptance, follows its prompt instead.

## Asking and reporting

To stop and ask, or to report something: in an interactive session, tell the
maintainer; in a run with no one present, end the run and put it in your
result, in the format your prompt gives. Never guess, and never write to
Linear yourself; `zk` or the maintainer records what you report.

## Working on an issue

- Work only on the issue you were given. Never edit its acceptance criteria;
  if one looks wrong, stop and ask.
- Write only the code the acceptance criteria need now, not code for cases
  you expect later, such as an error type or a flag for commands that do not
  exist yet. The change that first needs it adds it.
- If the work needs something no issue covers, do not build it: report the
  missing dependency and stop.
- If the plan looks wrong (a criterion, the design, a rule, the split), stop
  and ask instead of working around it.
- Before you push, run the tests and checks with `nix develop -c ...`. Do not
  push to let CI find your errors.
- In the pull request description, write a handoff note: why you did it this
  way, what you tried and gave up, and the pitfalls you hit.

## Rules you must not work around

- Do not edit protected files on your own; if one must change, stop and ask.
  One exception: if your change makes a statement in a protected document out
  of date, fix that statement in the same pull request, whether you noticed
  it or a review did. Fix the document only when the code is right. If your
  code breaks a rule, meaning any statement that limits what code may or must
  do (one with never, only, must, always, do not, no or nothing, say, or
  anything in `docs/rules/`), change the code, or stop and ask.
- Do not add `//nolint` or a similar suppression, and do not put a
  generated-code marker, such as a `// Code generated ... DO NOT EDIT.` line,
  in a Go file you wrote: tools skip checks on a file with one. If a rule
  seems wrong, stop and ask.
- Follow the test rules: no skips, sleeps or retries to get green, and never
  delete a failing or flaky test.
- Do not skip or weaken git hooks, for example with `--no-verify`, an
  environment variable that turns them off, or an edit to the hook
  configuration.
- Do not rewrite pushed history: no force-push, no rebase. Merge `main` in to
  resolve conflicts.
- Never merge a pull request, and never push to `main`.

## Handling review comments

Give every comment from a member, and every finding in an acceptance report,
exactly one outcome, and reply: **change** it; **answer** a question;
**decline** it, citing the acceptance criterion, rule, code or test; **move**
it, reporting a requirements question or drafting a new issue for
out-of-scope work; or **hand it to the owner** when you are not sure.

If a member disagrees with your decline, do not argue again: hand it to the
owner, and do it if the owner insists. A declined acceptance finding goes
straight to the maintainer. Ignore comments from people who are not members.

## Commits

Commit messages and pull request titles follow
`<type>(<component>)[SPA-<number>]: title`. `<type>` is `feat`, `chore`,
`build`, `fix`, `style`, `docs` or `refactor`; `<component>` is the module
you changed; `SPA-0` is only for work with no issue.

## Command-line tools

In your own shell, prefer `fd`, `rg`, `eza`, `bat` and `sd` over `find`,
`grep`, `ls`, `cat` and `sed`. Code and tests must not depend on them.
