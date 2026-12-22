# Step 1: Issue review

## Entry

A draft issue enters this step when the writer, who is also the driver in this step, posts it and sets the issue to Spec Review.

## Work

The review below, then the summary and its check. Before each round, the writer handles the maintainer's new comments (see `docs/workflow/README.md`, "The maintainer's comments"). The reviewer follows "Reviewers" in `docs/workflow/README.md`.

Before the maintainer approves an issue, the other vendor's AI reviews it. A mistake in an acceptance criterion carries into the code, the tests and every review after them, so the issue is the cheapest place to catch it. Every issue is reviewed, whatever its size: size does not show risk, and a small issue takes one short round.

Until `zk patrol` runs it (M5), the review is started by hand. The writer, who wrote the draft, starts each round as a fresh session of the reviewer, in a clean checkout of the latest main branch, with the brief in `docs/workflow/1-issue-review-brief.md`. As in `docs/workflow/4-pr-review.md`, "Protected-document review", the reviewer comes from a different vendor than the writer, and its brief never lists what the writer is worried about. The reviewer reads the issue, its comments, the issues related to it (such as those it blocks), the PRD, the repository's documents and the code itself; nobody hands it excerpts. The writer's doubts go into the draft itself, as open questions that everyone can see, and the reviewer gives its view on each. The draft starts with a notice that says it is a draft, and which version. Right after it comes a section "Worth doing" that answers, before anything else: should this be done at all, what goes wrong without it, does something that exists already cover it, which parts of it are really needed, and could it be smaller?

The reviewer checks that:

1. the work is needed at all, and so is each part of it: what goes wrong without it, whether something that exists already covers it, and whether a smaller version would do. This is checked first;
2. the draft agrees with the PRD, the milestone and the repository's documents;
3. each acceptance criterion is exact enough to become a test, and what the draft says matches what the program really does, such as its output, order and exit codes;
4. no code that is wrong can pass every criterion. This matters most;
5. every behavior the draft describes has a criterion, and the draft asks for no behavior, and no code for later issues, that no criterion needs;
6. the design fits the architecture, and any notes for the coding agent point it the right way;
7. the issues that come after it get what they need from it;
8. the risk section says rightly whether the issue touches a sensitive area, and, for an issue that does, the design has no security hole (see `docs/workflow/README.md`, "Security").

When a criterion cannot become an end-to-end test that CI runs, it is one of four cases. A vague one is rewritten as something you can observe, such as an output or an exit code, and then becomes such a test. A change that only GitHub can run or enforce is checked after it takes effect (see `docs/done.md`, "Evidence"). A behavior that only runs on the maintainer's machine gets a local-only end-to-end test. A judgment call is not a criterion: it becomes a soft rule, or an item under "needs your eyes".

The review happens on the Linear issue, where the maintainer can read it. In v1 the writer, the reviewer and the maintainer all post under the same Linear account, so every comment from the writer or the reviewer opens with a line that says who wrote it and, for a round's comments, which round.

- **Each round:** the reviewer posts one new comment on the issue. It opens with the round and the verdict, and from round 2 on says which points from the last round are settled. In round 1, and later when its view changes, it says whether the work is worth doing. Then it lists what must change and what could: each item says, in plain language, what the problem is, an example of what would go wrong (or, for an item saying that something should not be done, what already covers it or why it costs more than it gives), and what to change, and the technical detail follows, folded away. Last, it gives its choice and reason on each open question in the draft; from round 2 on, only on new, changed or still disputed ones, and on any it has not answered yet. The writer replies in that comment's thread, handles every item in one of the four ways that "Protected-document review" lists (in `docs/workflow/4-pr-review.md`), folds its technical detail away in the same way, and puts the new draft in the issue description. The next round checks what changed and the writer's replies.
- **When the reviewer says the whole issue should not be done**, that is its first must-change item, and in that round it reviews neither the criteria nor the open questions. If the writer agrees, the rounds stop. If not, the writer says why in its reply, and the next round decides once more, as long as one of the 3 rounds is left; if they still disagree, or no round is left, the rounds stop too. Either way the writer posts the summary, has it checked, and moves the issue to Needs Clarification (see "Going back").
- **Stop** after 3 rounds (a detail review after the maintainer's decision has its own 3, see "Going back"), or when the reviewer has nothing left that must change. The writer still replies to the last round and applies what it accepts, then starts no new round. Points still in dispute go into the summary, with each side's reasons.
- **Plain language both ways.** The comments are written for the maintainer, who should not need the code to follow them. Every comment, the writer's as well as the reviewer's, says everything once in Chinese and once in English, and gives the technical detail only once.
- **The maintainer gets a summary:** a new comment on the issue from the writer, in plain language, about one screen in Chinese and one in English. It opens with the answer on whether the work is worth doing, then says what the issue does, what the review changed, what it did not change and why, and what is left to decide, each with a recommendation. Every point links to the discussion it comes from. Then comes the summary check (see `docs/workflow/README.md`, "Summaries"); its session replies under the summary.

Until the maintainer approves, the writer moves the issue's status, so that it shows who has to act: Spec Review while the writer and the reviewer go back and forth, and Awaiting Approval once the summary check is done, except when the rounds stopped because the reviewer opposes the whole issue: then Needs Clarification (see "Going back").

## Done

The maintainer approves an issue by moving it to Todo; no agent ever does. After approval, the writer removes the draft notice and the open questions, writes in the options the maintainer chose, and changes nothing else. Once the issue is picked, only the maintainer changes its criteria, for example as the answer to a clarification, and the change is highlighted (see `docs/workflow/5-handoff.md`, "Highlighted, not failed").

## Going back

- When the writer and the reviewer cannot go on without the maintainer's answer, the writer moves the issue to Needs Clarification; once the maintainer answers, the writer moves it back to Spec Review and the review goes on.
- When the reviewer says the whole issue should not be done and the rounds stopped for that (see "Work"), the maintainer decides. To drop it, the maintainer moves the issue to Canceled; no agent ever cancels an issue. To go on, the maintainer says so in a comment on the issue, as with any clarification, and the writer moves the issue back to Spec Review, so that the next reviewer reads the decision. Whether to do the work is then settled: later reviews no longer oppose the whole issue, only its details and whether a part can be cut. The detail review gets up to 3 rounds of its own, numbered on from the earlier rounds, so that no round number appears twice.
- If a chosen option, or any later edit before the issue is picked, changes a criterion in a way the review did not cover, the writer puts the draft notice back and moves the issue back to Spec Review.
