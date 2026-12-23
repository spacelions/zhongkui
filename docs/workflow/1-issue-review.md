# Step 1: Issue review

## Entry

A draft issue enters this step when the writer, who is also the driver in this step, posts it and sets the issue to Spec In Progress.

## Work

The review below. Before each round, the writer handles the maintainer's new comments (see `docs/workflow/README.md`, "The maintainer's comments"). The reviewer follows "Reviewers" in `docs/workflow/README.md`.

Before the maintainer approves an issue, the other vendor's AI reviews it. A mistake in what the issue asks for carries into the code, the tests and every review after them, so the issue is the cheapest place to catch it.

A simple issue skips this review. The driver writes its page and puts under "Decisions for the maintainer": "Simple: suggest no issue review, no tech spec, fast lane", with the reason. The maintainer decides: approving it with the comment that says no tech spec is needed puts it in the fast lane (see `docs/workflow/2-design.md`, "Skipping this step"), and the only AI review it gets is the pull request review. If the maintainer wants a review, the driver starts one. A change to permissions, CI or security configuration is never suggested as simple.

Until `zk patrol` runs it (M5), the review is started by hand. The writer starts each round as a fresh session of the reviewer, in a clean checkout of the latest main branch, with the brief in `docs/workflow/1-issue-review-brief.md`. The reviewer comes from a different vendor than the writer, and its brief never lists what the writer is worried about. The reviewer reads the issue, its comments, the issues related to it (such as those it blocks), the PRD, the repository's documents and the code itself; nobody hands it excerpts.

The description opens with the "Latest" line and the maintainer's page (see `docs/workflow/README.md`, "The maintainer's page"), whose first part, "Worth doing", says yes or no before anything else; while the issue is a draft, the "Latest" line says so, and which version. The writer's doubts go under "Decisions for the maintainer" as open questions, each with a recommendation, and the reviewer gives its view on each. For a small change, the writer may recommend there that the maintainer waive the tech spec and so put the issue in the fast lane, and says why (see `docs/workflow/2-design.md`, "Skipping this step"). Below the page, folded away, come the acceptance criteria, what the issue does not do, the areas it affects, the risk and the dependencies.

This step owns the what, not the how (see `docs/workflow/README.md`, "What and how"). The issue says only whether the work is worth doing, the behavior seen from outside, the acceptance criteria, what it does not do, the areas it affects in words the maintainer understands, the risk and the dependencies. It names no code files, functions or data structures, and no options of the tools that code or workflows call, except for the two kinds of thing that still count as what. How the work is done goes into the tech spec in step 2.

Each acceptance criterion is a result you can observe, in one plain sentence, such as an output, an exit code or a check result. Exact commands, inputs and edge cases belong in the tech spec or the tests. When a criterion cannot become an end-to-end test that CI runs, it is one of these: a change that only GitHub can run or enforce, checked after it takes effect (see `docs/done.md`, "Evidence"); a behavior that only runs on the maintainer's machine, which gets a local-only end-to-end test; or a judgment call, which is not a criterion but a soft rule or an item for the maintainer's eyes.

The reviewer checks only that:

1. the work is worth doing, and so is each part of it: what goes wrong without it, whether something that exists already covers it, and whether a smaller version would do. This is checked first;
2. the what is right: it agrees with the PRD, the milestone and the repository's documents, matches what the program really does today, gives the issues after it what they need, says only what, and its risk section says rightly whether the issue touches a sensitive area (see `docs/workflow/README.md`, "Security");
3. each acceptance criterion can be checked: it is a result you can observe, every behavior the draft asks for has one, and together they really show that the goal is met.

Looking for a way that wrong code could pass the criteria is not this step's job: the pull request review does it, with the code and the tests in front of it.

The review happens on the Linear issue. In v1 the writer, the reviewer and the maintainer all post under the same Linear account, so every comment from the writer or the reviewer opens with a line that says who wrote it and, for a round's comments, which round.

- **Each round:** the reviewer posts one new comment on the issue: the round and the verdict, from round 2 on which points from the last round are settled, in round 1 whether the work is worth doing, then what must change, what could, and its view on each open question. The writer replies in that comment's thread, handles every item in one of the four ways that "Protected-document review" lists (in `docs/workflow/5-pr-review.md`), and rewrites the draft and its page. The next round checks what changed and the writer's replies.
- **When the reviewer says the whole issue should not be done**, that is its first must-change item, and in that round it reviews nothing else. The writer agrees or says why not, brings the page up to date, and the issue moves to Spec Needs Input (see "Going back").
- **Rounds:** one round; one more only to re-check the fix for a real must-change item that was not trivial (see `docs/workflow/README.md`, "Reviewers"). Points still in dispute go on the page under "Decisions for the maintainer", with each side's reasons.

Until the maintainer approves, the writer moves the issue's status, so that it shows who has to act: Spec In Progress while the writer and the reviewer go back and forth, and Spec Awaiting Approval once the page is up to date, except when the rounds stopped because the reviewer opposes the whole issue: then Spec Needs Input (see "Going back"). Only the maintainer moves the issue to Todo or to Canceled.

## Done

The maintainer approves an issue by moving it to Todo; no agent ever does. When approving it, the maintainer may post the comment that says no tech spec is needed (see `docs/workflow/README.md`, "The maintainer's comments"), so that it skips step 2 (see `docs/workflow/2-design.md`, "Skipping this step"). After approval, the writer updates the "Latest" line so that it no longer says draft, moves the options the maintainer chose from the open questions into the page's Consensus and into a "Decided" list in the folded details, and changes nothing else. The issue waits in Todo until the maintainer picks it, which starts step 2. Once the issue is picked, only the maintainer changes its criteria, for example as the answer to a clarification, and the change is highlighted (see `docs/workflow/6-handoff.md`, "Highlighted, not failed").

## Going back

- When the writer and the reviewer cannot go on without the maintainer's answer, the writer moves the issue to Spec Needs Input; once the maintainer answers, the writer moves it back to Spec In Progress and the review goes on.
- When the reviewer says the whole issue should not be done and the rounds stopped for that (see "Work"), the maintainer decides. To drop it, the maintainer moves the issue to Canceled; no agent ever cancels an issue. To go on, the maintainer says so in a comment on the issue, as with any clarification, and the writer moves the issue back to Spec In Progress, so that the next reviewer reads the decision. Whether to do the work is then settled: later reviews no longer oppose the whole issue, only its details and whether a part can be cut. The detail review gets one round of its own, numbered on from the earlier rounds, with a re-check when needed.
- If a chosen option, or any later edit before the issue is picked, changes a criterion in a way the review did not cover, the writer marks the "Latest" line as a draft again and moves the issue back to Spec In Progress.
