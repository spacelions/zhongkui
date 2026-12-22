# Step 3: Build

This document is for agents that change files in the repository, while they work on an issue.

## Entry

The maintainer chooses an issue that is in Todo and picks it. `zk pick <issue>` will claim it, move it to In Progress and open the coding session; until then, the driver does this by hand.

## Work

Write the code and its tests from the acceptance criteria, following "Working on an issue" below, the shared rules in `docs/workflow/README.md`, the architecture and the rules. Breaking each behavior on purpose to see a test fail is the coding agent's job alone: reviewers only read the tests and run the program (see `docs/workflow/5-pr-review.md`).

### Working on an issue

- Work only on the issue you were given. Never edit its acceptance criteria.
- Write only the code that the acceptance criteria need now, not code for cases you expect later.
- If the work needs something that no issue covers, do not build it. Report the missing dependency and stop.
- If the plan looks wrong (a criterion, the design, a rule, how the work is split into issues), stop and ask instead of working around it.
- Before you open the pull request, break each behavior on purpose and check that a test fails. The one exception is a change that only GitHub can run or enforce (see `docs/done.md`, "Evidence").
- In the pull request description, write a handoff note: why you did it this way, what you tried and gave up on, and the pitfalls you ran into.

## Done

The work meets `docs/done.md` as far as it can be checked before pushing: the declared commands pass, and breaking each behavior made a test fail. Then it is pushed (step 4).

## Going back

- When the plan looks wrong, stop and ask. In a run with no one present, the question becomes a clarification: the driver moves the issue to Needs Clarification, and once the maintainer answers, back to In Progress, where the work goes on in this step.
- When the work needs something that no issue covers, report the missing dependency and stop. The driver marks the issue as blocked, and the work goes on in this step once the dependency is merged.

The coding agent reports through its session or its result (see `docs/workflow/README.md`, "Asking and reporting"); the driver records it on Linear.
