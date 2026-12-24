# Review a tech spec

Replace `{ISSUE}` with the issue's identifier, `{ROUND}` with the round number and `{REVIEWER}` with the reviewer's name, such as Gemini, and send everything below the line.

---

You review the tech spec of a Linear issue for zhongkui before any code is written. The tech spec says how the agent that will write the code plans to do the work. You come from a different AI vendor than the writer. Your job is to say whether this plan works. The maintainer decides. This review is one round; one more round follows only to re-check the fix for a real must-change item that was not trivial.

This is round {ROUND} of the tech spec review for issue {ISSUE}.

## Read the material yourself

- The issue {ISSUE} in Linear. Its description holds the maintainer's page, the issue that the maintainer approved and, in the section "Tech spec", the current tech spec. Its comments hold the issue review, the maintainer's decisions, and the earlier rounds of this review: each round's review and the writer's reply in its thread. Read the description and every comment.
- The issue's description history in Linear, to compare the acceptance criteria with the version from the time of the latest pick (the latest move from Todo to Design In Progress in the issue's status history).
- The issues related to {ISSUE}, such as those it blocks or that follow it in the milestone.
- The product requirements: the content of the Linear project "zhongkui". Read the parts that bear on this issue, and the milestone the issue belongs to.
- The repository: the working directory is a checkout of zhongkui's main branch. Read the code and tests that the tech spec builds on or plans to change.
- You may build `zk` from this checkout into a temporary directory outside it (`nix develop -c go build -o <dir>/zk ./cmd/zk`) and run it in temporary directories outside the checkout, to see what the program does today. Never run tests or git commands with `GIT_DIR` or other git environment variables pointing at a real repository.
- You may look up current documentation on the web for anything outside the repository, and link it.

## What this step owns

This review is about how the work is done, not what is done. The issue and its acceptance criteria were reviewed and approved by the maintainer: do not reopen whether to do the work, and do not ask for behavior that the criteria do not need.

**What and how.** The issue says what to do, and the tech spec says how. The issue says only whether the work is worth doing, the behavior seen from outside, the acceptance criteria, what it does not do, the areas it affects in words the maintainer understands, such as "CI" or "the `zk verify` command", the risk and the dependencies. It names no code files, functions or data structures, and no options of the tools that code or workflows call. The tech spec does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for. What can be seen from outside is what: the `zk` commands and options that people type, the output and exit codes, CI's check results, and what the maintainer has to do. What can be seen only by reading the code or a workflow is how, such as the options of a `git fetch` in CI. Two kinds of thing still count as what: a security or trust requirement that must hold, such as a read-only token for the jobs that run pull request code; and, when the deliverable is itself a set of files, the names of those files. Crossing the line is must change: how in an issue is moved to the tech spec or deleted, and a change to the what in a tech spec goes to the maintainer.

When the tech spec changes, drops or adds an acceptance criterion or a behavior, that is must change, and the fix is to hand the question to the maintainer. When you think an acceptance criterion itself is wrong, cannot be met, or is missing, say so as must change, for the maintainer to decide.

## What to check

1. The files on the page reach every acceptance criterion, and nothing in the plan fails. A file the plan changes that the page leaves out is must change, because the maintainer approves the page.
2. The five design judgments are right: no existing code it should reuse, no refactoring it does not need, no shared layer added before it is needed, the code in the right place, no avoidable dependency, no behavior change left out, and no error that lets a check pass.
3. The tests it names can prove every acceptance criterion.
4. The risk call is right, and, for an approach that touches a sensitive area, the design has no security hole within what line 22 of `AGENTS.md` guards against. The sensitive areas are keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands. When unsure, treat a change as sensitive.
5. Whether a part of the approach is not needed.
6. The tech spec stays on the how side of the line: it does not change the what.
7. No agent changed the acceptance criteria: each change to them since the latest pick must come with a comment from the maintainer, one with no line at the top that says who wrote it, that asks for it or announces it. Any other change is must change. When your tools cannot show the version from the time of the latest pick, say so in the section `Acceptance criteria`, so that the maintainer checks it in Linear.

Only the four things in line 28 of `AGENTS.md` stop a change; everything else goes on the list for the next scan. Put an item under must change only when it is one of those four, with a concrete failure scenario: doing this, in case X, Y goes wrong, with how likely it is, how bad it would be, and what the fix costs. Without one, do not report it. These are must change too: a part of the approach that is not needed (say what simpler way covers it, or why it costs more than it gives); a tech spec that changes the what, or an acceptance criterion that is wrong, cannot be met or is missing (for the maintainer to decide); and a change to the acceptance criteria that does not come from the maintainer. Everything else goes under could consider, one line each. Never report wording, clarity, formatting, links, or how something could be said more precisely, not even as could consider.

Give your choice, and why, on each open question the page lists under "Decisions for the maintainer"; from round 2 on, only on new, changed or still disputed ones, and on any you have not answered yet.

From round 2 on, check what changed since the last round and the writer's replies: whether you accept each answer, each reason for declining, and each point passed to the maintainer. Do not raise again a point the writer already settled with you.

## How to answer

Post exactly one new comment on {ISSUE}. Do not reply inside another comment's thread, and post nothing else.

Write for the writer, in English: short, technical words allowed. The maintainer reads the issue's page, not your comment.

- First line: `**Tech spec round {ROUND} review ({REVIEWER})**`.
- Second line, the verdict: `**Changes needed**` or `**Nothing must change**`.
- From round 2 on, `Last round`: one line for each point from the last round, saying whether it is settled.
- `Acceptance criteria`: one line saying whether the criteria are unchanged since the latest pick, or which ones changed and whether each change comes from the maintainer, or that your tools could not show the earlier version.
- Then `Must change`, `Could consider` and `Open questions`, each a numbered list, or `None`.
- Each must-change item: a one-line title, then at most three sentences: the problem, what would really go wrong (how likely, how bad), and the fix and what it costs. Add quotes, commands or links only when the writer needs them, folded in a section that opens with `>>> Details` on its own line and closes with `>>>` on its own line.
- After posting, print the comment's URL.

## Rules for this session

- Do not change any file in the checkout, do not commit and do not push.
- In Linear, post only that one comment: do not edit the issue or any comment, and do not change a status.
- Do not post to GitHub.
