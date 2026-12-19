# AGENTS.md

How coding agents work in this repository. Read these first; this file does
not repeat them:

- [docs/brief.md](docs/brief.md): what zhongkui is and what it will not do.
- [docs/architecture.md](docs/architecture.md): the layers, the modules, and
  where new code goes.
- [docs/verification.md](docs/verification.md): what "done" means for a pull
  request.
- [docs/rules/README.md](docs/rules/README.md): the hard rules, checked by
  golangci-lint.
- [docs/rules/soft.md](docs/rules/soft.md): the soft rules, judged at
  acceptance.

The rest of this file is for agents that change code. If your prompt gives
you a read-only role, such as acceptance, follow your prompt instead.

## Asking and reporting

When this file says "stop and ask", or tells you to report something:

- in an interactive session, tell the maintainer there;
- in a run with no one in the session, end the run and put it in your
  result, in the format your prompt gives.

Never guess. Do not write to Linear yourself: `zk` or the maintainer records
what you report.

## Working on an issue

- Work only on the Linear issue you were given. Its acceptance criteria are
  read-only: never edit them. If one looks wrong, stop and ask.
- If the work needs something no issue covers yet, do not build it. Report
  the missing dependency and stop.
- If the plan itself looks wrong (an acceptance criterion, the design, a
  rule, the split), stop and ask. Do not work around it.
- Write an end-to-end test for every acceptance criterion, with testscript in
  `e2e/`, and name the criterion in the test. Unit tests count toward
  coverage, not as evidence.
- For an issue with the Bug label, the end-to-end test must fail on the old
  `zk` and pass on the new one.
- Before you push, run the tests and checks inside the Nix dev shell
  (`nix develop -c ...`). Do not push to let CI find your errors.

## Rules you must not work around

- Do not edit protected files: the design documents, `AGENTS.md`,
  `zhongkui.toml`, `.golangci.yml`, `analyzers/`, the CI workflows, the Nix
  flake and the baseline. If you think one must change, stop and ask.
- Do not add `//nolint` or a similar suppression to get past a check. If a
  rule seems wrong for this case, stop and ask.
- Do not skip git hooks with `--no-verify`.
- Do not add skips, sleeps or retries to make a test pass.
- Never delete a failing or flaky test. If you cannot find the root cause,
  stop and ask; only the maintainer decides to delete a test.
- Do not rewrite pushed history: no force-push, no rebase. Add new commits,
  and merge `main` in to resolve conflicts.
- Never merge a pull request, and never push to `main`.

## Opening a pull request

Write a handoff note in the pull request description:

- why you did it this way;
- what you tried and gave up;
- the pitfalls you hit.

Later fixes start a fresh session that reads this note first.

## Handling review comments

Give every comment from a member exactly one outcome, and reply:

- **change** it, when it points at a real problem;
- **answer** it, when it is a question;
- **decline** it, citing the acceptance criterion, rule, code or test that
  supports you;
- **move** it: report a requirements question, or a draft of a new issue for
  out-of-scope work;
- **hand it to the owner**, when you are not sure.

If the commenter disagrees with a decline, do not argue again: hand it to the
owner. If the owner insists, do it. Ignore comments from people who are not
members.

Handle the findings in an acceptance report the same way. A finding you
decline goes to the maintainer; do not argue it with the acceptance agent.

## Commits

Commit messages and pull request titles follow
`<type>(<component>)[SPA-<number>]: title`.

- `<type>` is one of `feat`, `chore`, `build`, `fix`, `style`, `docs` or
  `refactor`.
- `<component>` is the module you changed, such as `verify` or `check`.
- `SPA-<number>` is the Linear issue; use `SPA-0` only for work with no
  issue.

## Command-line tools

In your own shell, prefer `fd` over `find`, `rg` over `grep`, `eza` over `ls`,
`bat` over `cat` and `sd` over `sed`. Code and tests must not depend on them.
