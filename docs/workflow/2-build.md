# Step 2: Build

This document is for agents that change files in the repository, while they work on an issue.

## Working on an issue

- Work only on the issue you were given. Never edit its acceptance criteria.
- Write only the code that the acceptance criteria need now, not code for cases you expect later.
- If the work needs something that no issue covers, do not build it. Report the missing dependency and stop.
- If the plan looks wrong (a criterion, the design, a rule, how the work is split into issues), stop and ask instead of working around it.
- Before you open the pull request, break each behavior on purpose and check that a test fails. The one exception is a change that only GitHub can run or enforce (see `docs/done.md`, "Evidence").
- In the pull request description, write a handoff note: why you did it this way, what you tried and gave up on, and the pitfalls you ran into.
