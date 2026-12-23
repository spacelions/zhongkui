# Step 2: Tech spec review

How the agent that will write the code says how it will do the work, before it writes any code, and how that plan is reviewed and approved. Without this step, the how is first seen in the pull request review, when changing it costs the most.

## Entry

The maintainer picks an issue in Todo, and the issue moves to Design In Progress. `zk pick <issue>` will do this and open the session that writes the tech spec; until then, the driver does it by hand.

### Skipping this step

- A plain documentation change that touches no protected file skips this step.
- Every other issue goes through it, unless the maintainer comments "不用技术方案" ("no tech spec needed") on the issue, with no line at the top that says who wrote it, usually when approving it.

When an issue skips this step, picking it moves it straight to Code In Progress and opens the coding session (see `docs/workflow/3-build.md`).

## Work

The writer is the agent that will write the code: the vendor of the coding role in `.zhongkui/config.toml`, today Claude. The reviewer comes from the other vendor, today Gemini. Both use their vendor's strongest model. The writer changes no file in the repository, and writes to Linear only through the driver. The reviewer follows "Reviewers" and "Reviewers' permissions" in `docs/workflow/README.md`: its one outside action is one comment on the issue in Linear. Before each round, the driver handles the maintainer's new comments (see `docs/workflow/README.md`, "The maintainer's comments").

### What this step owns

This step owns the how, not the what (see `docs/workflow/README.md`, "What and how"). The tech spec does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for; when something is wrong with the what, the writer hands it to the maintainer. What can be seen from outside, such as the `zk` commands and options, the output and exit codes, CI's check results and what the maintainer has to do, is what; what can be seen only by reading the code or a workflow is how. Two kinds of thing still count as what: a security or trust requirement that must hold, and the names of files when the files are themselves the deliverable. A tech spec that changes the what is must change, and goes to the maintainer.

### The tech spec

The tech spec is the section "技术方案 · Tech spec" in the issue's description. It replaces the notes for the coding agent that issues used to carry. Adding this section or changing it does not count as changing the acceptance criteria. In this step the writer changes only that section and the "Latest" line of the description, and never the acceptance criteria. The tech spec covers:

1. how the related code works today;
2. the new approach, and how its parts fit together;
3. which modules it expects to change;
4. what has to be refactored first, and why;
5. which test proves each acceptance criterion;
6. the approaches considered and not chosen, and why;
7. the risk: whether the approach touches a sensitive area, and, when it does, whether the design has a security hole (see `docs/workflow/README.md`, "Security").

For an issue that changes no code, an item that does not apply says "不适用" ("not applicable") and why. The writer's doubts go into the tech spec as open questions that everyone can see, and the reviewer gives its view on each.

### The review

Until `zk patrol` runs it (M5), the driver starts each round by hand: a fresh session of the reviewer, in a clean checkout of the latest main branch, with the brief in [2-design-review-brief.md](2-design-review-brief.md). The reviewer reads the issue, its comments and its description history, the issues related to it, the PRD, the repository's documents and the code itself; nobody hands it excerpts, and its brief never lists what the writer is worried about.

The reviewer checks that:

1. the approach is the simplest one that meets the acceptance criteria, with no layer that is not needed;
2. it fits the architecture;
3. the refactoring it plans is needed first, and stays inside the issue;
4. the tests it names can prove every acceptance criterion;
5. the risk call is right, and, for an approach that touches a sensitive area, the design has no security hole;
6. the tech spec stays on the how side of the line: it does not change the what (see `docs/workflow/README.md`, "What and how");
7. no agent changed the acceptance criteria: each change to them since the latest pick comes from the maintainer, through a comment that asks for it or announces it (see `docs/workflow/1-issue-review.md`, "Done"). The reviewer compares the criteria with the version in Linear's description history from the time of the latest pick. When its tools cannot show that version, it says in its comment that it could not check this, and the maintainer checks it in Linear before approving.

Must change follows "Reviewers" in `docs/workflow/README.md`: a real failure; a part of the approach that is not needed, with the simpler way that covers it or why it costs more than it gives; a tech spec that changes the what; or a change to the acceptance criteria that does not come from the maintainer.

- **Each round:** the reviewer posts one new comment on the issue, opening with "第 N 轮技术方案审查 · Tech spec round N review" and its verdict, and from round 2 on says which points from the last round are settled. The writer replies in that comment's thread, handles every item in one of the four ways that `docs/workflow/5-pr-review.md`, "Protected-document review", lists, and brings the tech spec up to date (see `docs/workflow/README.md`, "The description is the short current version"). The next round checks what changed and the writer's replies.
- **Stop** after 3 rounds, or when the reviewer has nothing left that must change. The writer still replies to the last round and applies what it accepts, then starts no new round. Points still in dispute go into the summary, with each side's reasons.
- **Plain language both ways**, as in step 1: every comment, the writer's as well as the reviewer's, says everything once in Chinese and once in English, and gives the technical detail only once, folded away.

### The summary

Then the writer posts a new comment on the issue, opening with "技术方案总结 · Tech spec summary", in plain language, about one screen in Chinese and one in English. It says:

- the approach, in plain words;
- what the review changed;
- what was not adopted, and what is still disputed, each with its reasons;
- whether the work touches a sensitive area;
- whether the acceptance criteria changed since the latest pick: if not, that they are unchanged; if the maintainer changed them, which ones, each with a link to the maintainer's comment;
- what is left for the maintainer to decide, each with a recommendation;
- how many rounds there were, and how many must-change items each round had.

Every point links to the discussion it comes from. Then comes the summary check (see `docs/workflow/README.md`, "Summaries"). Its session comes from the other vendor, also checks that no agent changed the acceptance criteria, and replies under the summary with a comment that opens with "技术方案总结核对 · Tech spec summary check".

### Statuses

The maintainer's pick moves the issue from Todo to Design In Progress. The driver keeps it there while the writer and the reviewer go back and forth, moves it to Design Needs Input for a clarification (see "Going back"), and moves it to Design Awaiting Approval once the summary check is done. When the maintainer comments there instead of approving, the driver moves it back to Design In Progress (see "Going back"). After approving the tech spec, the maintainer moves the issue to Code In Progress (see "Done"). No agent ever moves an issue from the Design stage to the Code stage.

## Done

The maintainer approves the tech spec with a comment on the issue that says "批准方案" ("tech spec approved"), with no line at the top that says who wrote it, and then moves the issue to Code In Progress. Whether a tech spec is approved depends on that comment alone (see "Approval"): the move to Code In Progress is not an approval on its own. No agent ever posts that comment.

### Approval

A tech spec counts as approved only when all four of these hold:

1. the tech spec section has no "可能过时" ("may be stale") mark;
2. since the latest pick, the move from Todo to Design In Progress, the issue has not been back in Todo, and it has a tech spec summary, of which the latest is the one that counts;
3. the latest summary check of that summary passed: it found the summary fair; or it is the second check, which follows the writer's fix after a first check that found a problem, and the summary lists the points this check still thinks are played down (see `docs/workflow/README.md`, "Summaries"). A first check that found a problem is never a pass;
4. after that check, the maintainer commented "批准方案" on the issue, with no line at the top that says who wrote it.

If any one is missing, the tech spec is not approved. The time of the latest pick comes from Linear's status history, which records when each status started and ended, and not from the activity log, which merges changes made close together. Who moved a status does not count: Linear records the changes made by its GitHub automations, by the maintainer and by agents all under the maintainer's name, so they cannot be told apart. That is why approval is read from the comment alone.

### After approval

When the driver (by hand until M5, then `zk patrol`) finds an issue in Code In Progress with no pull request, or only draft pull requests, it first checks that the tech spec is approved, or that the issue skips this step (see "Skipping this step"). If neither holds, it moves the issue back to the last status it had before it entered the Code stage, as Linear's status history shows, such as a Spec status, Todo or a Design status, and says so in a comment on the issue. Otherwise the issue stays in Code In Progress, and when it has no pull request at all, the driver opens the coding session, which follows the tech spec (see `docs/workflow/3-build.md`).

## Going back

- When the work needs the maintainer's answer or decision, or the tech spec runs into the what (an acceptance criterion is wrong or cannot be met, or one is missing), the driver moves the issue to Design Needs Input. Once the maintainer answers, it moves the issue back to Design In Progress, and the review goes on with the rounds that are left. If all 3 rounds were used and the answer changed the acceptance criteria, the review gets up to 3 more rounds, numbered on from the earlier ones.
- When the maintainer comments on an issue in Design Awaiting Approval instead of approving it, the driver handles the comments (see `docs/workflow/README.md`, "The maintainer's comments") and moves the issue back to Design In Progress. The writer brings the tech spec up to date, and the next round reviews the change, with the rounds that are left, or, when none are left, up to 3 more, numbered on from the earlier ones. Then the writer posts a new summary, which gets its own summary check, before the issue goes back to Design Awaiting Approval.
- When the maintainer changes the acceptance criteria, the issue stays in this step: the tech spec follows the change, and the change is highlighted as usual (see `docs/workflow/6-handoff.md`, "Highlighted, not failed").
- To drop the work, the maintainer moves the issue to Canceled. No agent ever cancels an issue.
- When the issue is released with `zk release`, in the Design stage or the Code stage alike, it goes back to Todo, and the tech spec section is marked "可能过时" ("may be stale"). The next pick reviews the tech spec again: the writer brings it up to date and removes the mark, and the review gets up to 3 new rounds, numbered on from the earlier ones.
