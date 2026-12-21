# Step 2: Build

This document is for agents that change files in the repository, while they work on an issue.

## Working on an issue

- Work only on the issue you were given. Never edit its acceptance criteria.
- Write only the code that the acceptance criteria need now, not code for cases you expect later.
- If the work needs something that no issue covers, do not build it. Report the missing dependency and stop.
- If the plan looks wrong (a criterion, the design, a rule, how the work is split into issues), stop and ask instead of working around it.
- Before you push, run the tests and checks with `nix develop -c ...`. Do not push to let CI find your errors.
- Before you open the pull request, break each behavior on purpose and check that a test fails. The one exception is a change that only GitHub can run or enforce (see `docs/done.md`, "Evidence").
- In the pull request description, write a handoff note: why you did it this way, what you tried and gave up on, and the pitfalls you ran into.
- Do not wrap Markdown or pull request text: write each paragraph or list item on one line.

## Rules you must not work around

- Do not edit protected files on your own. If one must change, stop and ask. There is one exception: if your change makes a statement in a protected document out of date, fix that statement in the same pull request, whether you noticed it or a review did, but only when the code is right. If your code breaks a rule, change the code, or stop and ask. `docs/workflow/README.md`, "Keeping documents current", says what counts as a rule.
- Do not add `//nolint` or a similar suppression. Do not put a generated-code marker, such as a `// Code generated ... DO NOT EDIT.` line, in a Go file you wrote: tools skip checks on a file that has one. If a rule seems wrong, stop and ask.
- Follow `docs/done.md`, "Test rules".

The rules under "Never do these" in `AGENTS.md` also apply.

## Command-line tools

In your own shell, prefer `fd`, `rg`, `eza`, `bat` and `sd` over `find`, `grep`, `ls`, `cat` and `sed`. Code and tests must not depend on `fd`, `rg`, `eza`, `bat` or `sd`.
