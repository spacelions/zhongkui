# Step 3: Build

This document is for agents that change files in the repository, while they work on an issue.

## Entry

The issue is in Code In Progress: the maintainer moved it there after approving its tech spec, or the pick moved it there straight from Todo because the issue skips step 2. Either its tech spec is approved (see `docs/workflow/2-design.md`, "Approval") or the issue skips step 2: the maintainer posted the comment that says no tech spec is needed (see `docs/workflow/README.md`, "The maintainer's comments"), or it is a plain documentation change that touches no protected file (see `docs/workflow/2-design.md`, "Skipping this step"). The driver checks this before it opens the coding session, and otherwise moves the issue back (see `docs/workflow/2-design.md`, "After approval").

## Work

Write the code and its tests from the acceptance criteria and the approved tech spec, following "Working on an issue" below, the shared rules in `docs/workflow/README.md`, the architecture and the rules. Breaking each behavior on purpose to see a test fail is the coding agent's job alone: reviewers only read the tests and run the program (see `docs/workflow/5-pr-review.md`).

### Working on an issue

- Work only on the issue you were given. Never edit its acceptance criteria.
- Write only the code that the acceptance criteria need now, not code for cases you expect later.
- If the work needs something that no issue covers, do not build it. Report the missing dependency and stop.
- If the plan looks wrong (a criterion, the tech spec, a rule, how the work is split into issues), stop and ask instead of working around it.
- Follow the tech spec. A structural deviation from it needs the maintainer's approval in Linear before you make it: stop and ask. A deviation is structural when it changes a boundary between modules, how the data flows, a refactoring the tech spec planned, a dependency, or which test proves which acceptance criterion. A local change, such as splitting out a small internal function to stay within the function length limit, or a new name, needs only a line in the handoff note. When the issue skipped step 2, there is no tech spec to follow.
- Before you push, go over your own diff once more. Look for refactoring: logic repeated, code that could be simpler, an existing helper you did not use, code that can go. And check the diff against the rules already written: `docs/architecture.md`, the principles in `docs/done.md`, such as that nothing silently counts as passed, and the soft rules in `docs/rules/soft.md`. Fix what you find in this pull request. Refactoring that belongs elsewhere goes in your report, not in this pull request.
- Before you open the pull request, break each behavior on purpose and check that a test fails. The one exception is a change that only GitHub can run or enforce (see `docs/done.md`, "Evidence").
- In the pull request description, write a handoff note: why you did it this way, what you tried and gave up on, the pitfalls you ran into, and each local deviation from the tech spec. Keep the description short and current, with the maintainer's page at the top (see `docs/workflow/README.md`, "The maintainer's page").

## Done

The work meets `docs/done.md` as far as it can be checked before pushing: the declared commands pass, and breaking each behavior made a test fail. Then it is pushed (step 4).

## Going back

- When the plan looks wrong, or a structural deviation from the tech spec seems needed, stop and ask. In a run with no one present, the question becomes a clarification: the driver moves the issue to Code Needs Input, and once the maintainer answers, back to Code In Progress, where the work goes on in this step.
- When the work needs something that no issue covers, report the missing dependency and stop. The driver marks the issue as blocked, and the work goes on in this step once the dependency is merged.

The coding agent reports through its session or its result (see `docs/workflow/README.md`, "Asking and reporting"); the driver records it on Linear. Through this step the issue stays in Code In Progress, and only the driver moves it, to Code Needs Input and back.
