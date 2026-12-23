# Step 2: Tech spec review

How the agent that will write the code says how it will do the work, before it writes any code, and how that plan is reviewed and approved. Without this step, the how is first seen in the pull request review, when changing it costs the most.

## Entry

The driver picks an approved issue in Todo and moves it to Design In Progress (see `docs/workflow/1-issue-review.md`, "Done"). `zk pick <issue>` will do this and open the session that writes the tech spec; until then, the driver does it by hand.

### Skipping this step

- A plain documentation change that touches no protected file skips this step.
- Every other issue goes through it, unless the maintainer posts the comment that says no tech spec is needed (see `docs/workflow/README.md`, "The maintainer's comments"), usually when approving it.

When an issue skips this step, picking it moves it straight to Code In Progress and opens the coding session (see `docs/workflow/3-build.md`).

An issue whose tech spec the maintainer waived is in the fast lane: its pull request review has one round and no re-check (see `docs/workflow/5-pr-review.md`, "Fast lane"). A change to permissions, CI or security configuration still gets a tech spec and its reviews unless the maintainer waives it. Only the maintainer decides this, with that comment. Agents may recommend it, with the reason, under "Decisions for the maintainer" on the issue's page; the coding agent never decides it for itself, and the number of changed lines alone does not decide it.

## Work

The writer is the agent that will write the code: the vendor of the coding role in `.zhongkui/config.toml`, today Claude. The reviewer comes from the other vendor, today Gemini. Both use their vendor's strongest model. The writer changes no file in the repository, and writes to Linear only through the driver. The reviewer follows "Reviewers" and "Reviewers' permissions" in `docs/workflow/README.md`: its one outside action is one comment on the issue in Linear. Before each round, the driver handles the maintainer's new comments (see `docs/workflow/README.md`, "The maintainer's comments").

### What this step owns

This step owns the how, not the what (see `docs/workflow/README.md`, "What and how"). The tech spec does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for; when something is wrong with the what, the writer hands it to the maintainer. What can be seen from outside, such as the `zk` commands and options, the output and exit codes, CI's check results and what the maintainer has to do, is what; what can be seen only by reading the code or a workflow is how. Two kinds of thing still count as what: a security or trust requirement that must hold, and the names of files when the files are themselves the deliverable. A tech spec that changes the what is must change, and goes to the maintainer.

### The tech spec

The tech spec is the section "Tech spec" in the issue's description, folded below the page. When the tech spec's page first replaces the issue's page, the issue's page moves, unchanged, into the folded details as "Approved issue", so the maintainer's step-1 decisions stay in the description. Adding or changing the tech spec, the page, the "Latest" line or the "Approved issue" section does not count as changing the acceptance criteria. In this step the writer changes only those four, and never the acceptance criteria. The tech spec covers:

1. how the related code works today;
2. the new approach, and how its parts fit together;
3. the design judgments below;
4. the approaches considered and not chosen, and why;
5. the risk: whether the approach touches a sensitive area, and, when it does, whether the design has a security hole (see `docs/workflow/README.md`, "What we defend against" and "Security").

The design judgments answer five questions, in one or two lines each, with the reason:

1. Refactor first? Can the change go on top of the code as it is, or does something need tidying first, including a file or function that would pass its length or complexity limit?
2. What can be reused, should anything become shared code, and where does the code go? Name the existing functions, types and test helpers it uses, and any new dependency and why it cannot be avoided.
3. Does existing behavior change, and who is affected, such as a command's options or output, the configuration, or a check's name?
4. On an error, does it block or let through? A check must block.
5. Which tests prove each acceptance criterion?

For an issue that changes no code, an item that does not apply says "Not applicable" and why. The writer's doubts go on the page under "Decisions for the maintainer" as open questions, each with a recommendation, and the reviewer gives its view on each.

### The review

Until `zk patrol` runs it (M5), the driver starts each round by hand: a fresh session of the reviewer, in a clean checkout of the latest main branch, with the brief in [2-design-review-brief.md](2-design-review-brief.md). The reviewer reads the issue, its comments and its description history, the issues related to it, the PRD, the repository's documents and the code itself; nobody hands it excerpts, and its brief never lists what the writer is worried about.

The reviewer checks whether the plan works:

1. the files on the page reach every acceptance criterion, and nothing in the plan fails;
2. the design judgments are right: no existing code it should reuse, no refactoring it does not need, no shared layer added before it is needed, the code in the right place, no avoidable dependency, no behavior change left out, and no error that lets a check pass;
3. the tests it names can prove every acceptance criterion;
4. the risk call is right, and, for an approach that touches a sensitive area, the design has no security hole within `docs/workflow/README.md`, "What we defend against";
5. the tech spec stays on the how side of the line: it does not change the what (see `docs/workflow/README.md`, "What and how");
6. no agent changed the acceptance criteria: each change to them since the latest pick comes from the maintainer, through a comment that asks for it or announces it (see `docs/workflow/1-issue-review.md`, "Done"). The reviewer compares the criteria with the version in Linear's description history from the time of the latest pick. When its tools cannot show that version, it says in its comment that it could not check this, and the maintainer checks it in Linear before approving.

Must change follows "Reviewers" in `docs/workflow/README.md`: a concrete failure scenario, including a wrong design judgment; a part of the approach that is not needed, with the simpler way that covers it or why it costs more than it gives; a tech spec that changes the what; or a change to the acceptance criteria that does not come from the maintainer.

- **Each round:** the reviewer posts one new comment on the issue, opening with "Tech spec round N review" and its verdict, and from round 2 on says which points from the last round are settled. The writer replies in that comment's thread, handles every item in one of the four ways that `docs/workflow/5-pr-review.md`, "Protected-document review", lists, and brings the tech spec and the page up to date. The next round checks what changed and the writer's replies.
- **Rounds:** one round; one more only to re-check the fix for a real must-change item that was not trivial (see `docs/workflow/README.md`, "Reviewers"). Points still in dispute go on the page under "Decisions for the maintainer", with each side's reasons.

### The page

The page (see `docs/workflow/README.md`, "The maintainer's page") is about the tech spec, so the maintainer can see exactly what will be touched. Its Consensus opens with the five design judgments, one or two lines each, and then lists, in a list or a table, the files that will change: for each file, what changes, why, and what it achieves, such as which acceptance criterion it meets. After it come one short line on how the work is checked, the order of the changes when it matters, and the approaches not chosen, each with its reason. The page also says what the review changed, whether the work touches a sensitive area, and whether the acceptance criteria changed since the latest pick: if the maintainer changed them, which ones, each with a link to the maintainer's comment.

### Statuses

The pick moves the issue from Todo to Design In Progress. The driver keeps it there while the writer and the reviewer go back and forth, moves it to Design Needs Input for a clarification (see "Going back"), and moves it to Design Awaiting Approval once the review is done and the page is up to date. When the maintainer comments there instead of approving, the driver moves it back to Design In Progress (see "Going back"). Once the tech spec is approved, the driver moves the issue to Code In Progress (see "Done").

## Done

The maintainer approves the tech spec with the approval comment (see `docs/workflow/README.md`, "The maintainer's comments"). The driver then checks that it counts as approved (see "Approval") and moves the issue to Code In Progress; it never makes that move without the comment. Whether a tech spec is approved depends on that comment alone (see "Approval"): the move to Code In Progress is not an approval on its own. No agent ever posts that comment.

### Approval

A tech spec counts as approved only when all three of these hold:

1. the tech spec section has no "May be stale" mark;
2. since the latest pick, the move from Todo to Design In Progress, the issue has not been back in Todo, and a tech spec review round has run since that pick and since any later move from Design Awaiting Approval back to Design In Progress;
3. after the latest review round, and its re-check if there was one, the maintainer posted the approval comment.

If any one is missing, the tech spec is not approved. The time of the latest pick comes from Linear's status history, which records when each status started and ended, and not from the activity log, which merges changes made close together. Who moved a status does not count: Linear records the changes made by its GitHub automations, by the maintainer and by agents all under the maintainer's name, so they cannot be told apart. That is why approval is read from the comment alone.

### After approval

When the driver (by hand until M5, then `zk patrol`) finds an issue in Code In Progress with no pull request, or only draft pull requests, it first checks that the tech spec is approved, or that the issue skips this step (see "Skipping this step"). If neither holds, it moves the issue back to the last status it had before it entered the Code stage, as Linear's status history shows, such as a Spec status, Todo or a Design status, and says so in a comment on the issue. Otherwise the issue stays in Code In Progress, and when it has no pull request at all, the driver opens the coding session, which follows the tech spec (see `docs/workflow/3-build.md`).

## Going back

- When the work needs the maintainer's answer or decision, or the tech spec runs into the what (an acceptance criterion is wrong or cannot be met, or one is missing), the driver moves the issue to Design Needs Input. Once the maintainer answers, it moves the issue back to Design In Progress, and when the answer changed the acceptance criteria, one new round reviews the change.
- When the maintainer comments on an issue in Design Awaiting Approval instead of approving it, the driver handles the comments (see `docs/workflow/README.md`, "The maintainer's comments") and moves the issue back to Design In Progress. The writer brings the tech spec up to date, one new round reviews the change, numbered on from the earlier ones, and the writer brings the page up to date before the issue goes back to Design Awaiting Approval.
- When the maintainer changes the acceptance criteria, the issue stays in this step: the tech spec follows the change, and the change is highlighted as usual (see `docs/workflow/6-handoff.md`, "Highlighted, not failed").
- To drop the work, the maintainer moves the issue to Canceled. No agent ever cancels an issue.
- When the issue is released with `zk release`, in the Design stage or the Code stage alike, it goes back to Todo, and the tech spec section is marked "May be stale". The driver does not pick it again until the maintainer says to go on; when the maintainer has already asked for this step (see `docs/workflow/5-pr-review.md`, "Going back"), that is the answer. When an agent gave the issue up, the driver says why in a comment on the issue. The next pick reviews the tech spec again: the writer brings it up to date and removes the mark, and one new round reviews it, numbered on from the earlier ones.
