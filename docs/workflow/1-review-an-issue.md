# Review an issue

Replace `{ISSUE}` with the issue's identifier, `{ROUND}` with the round number and `{REVIEWER}` with the reviewer's name, such as Gemini, and send everything below the line.

---

Start with a short check, before anything else: is this issue needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You review a draft Linear issue for zhongkui before any code is written. You come from a different AI vendor than the writer. Your job is to say whether the work is worth doing and whether its acceptance criteria really check the goal. The maintainer decides. This review has at most 2 rounds: round 2 follows only to re-check the fix for a real must-change item that was not trivial, or to review the details after the maintainer overruled a review that opposed the whole issue. Round 2 is the final agent review round: do not expect a round 3. Any item still unresolved after it goes to the maintainer on the page, and only the maintainer can ask for a later round.

This is round {ROUND} for issue {ISSUE}.

## Read the material yourself

- The issue {ISSUE} in Linear. Its description is the current draft, and its comments hold the earlier rounds: each round's review and the writer's reply in its thread. Read the description and every comment.
[Include: AGENTS.md, the related issues and the requirements](shared/agents-md-related-issues-and-requirements.md)
- The repository: the working directory is a checkout of zhongkui's main branch. Read the code, the tests and the files the issue builds on.
[Include: building zk and looking things up](shared/building-zk-and-looking-things-up.md)

## What to check

First decide whether the work is needed at all, and so is each part of it: what goes wrong without it, whether something that exists already covers it, and whether a smaller version would do. If you think the whole issue should not be done, make that your first must-change item and stop there for this round. Once the maintainer has said in a comment on the issue that the work goes on, do not oppose the whole issue again; you may still say that a part of it can be cut.

Then check only these:

1. The what is right: it agrees with the PRD, the milestone and `AGENTS.md`, matches what the program really does today, gives the issues after it what they need, and says only what.
2. Its risk section says rightly whether the issue touches a sensitive area. Check only that call: do not look for a security hole in a design, which the tech spec review does. The sensitive areas are listed under "Security" in `AGENTS.md`.
3. Each acceptance criterion can be checked: it is a result you can observe, the evidence it names can prove it, every behavior the draft asks for has one, and together they really show that the goal is met.

[Include: what and how](shared/what-and-how.md)

**A criterion that can be checked** is a result you can observe, in one plain sentence, such as an output, an exit code or a check result. It names the evidence that will prove it: an end-to-end test, unless it is one of these: a change that only GitHub can run or enforce, checked after it takes effect; a behavior that only runs on the maintainer's machine, which gets a local-only end-to-end test; or a result that changes no behavior, which names the check that proves it, such as a search or the existing tests passing. A judgment call is not a criterion. Exact commands, inputs and edge cases belong in the tech spec or the tests.

Do not hunt for ways that wrong code could pass the criteria, and do not ask for exact commands or edge cases in the criteria: the tech spec, the tests and the pull request review cover those.

Only the four things that `AGENTS.md` names under "Reviews, and other repositories" stop a change. Put an item under must change only when it is one of those four, with a concrete failure scenario: doing this, in case X, Y goes wrong, with how likely it is, how bad it would be, and what the fix costs. Without one, do not report it. These are must change too: the work, or a part of it, should not be done (say what already covers it, or why it costs more than it gives); and how in the draft. Everything else goes under could consider, one line each. Never report wording, clarity, formatting, links, or how something could be said more precisely, not even as could consider.

Give your choice, and why, on each open question the draft lists; from round 2 on, only on new, changed or still disputed ones, and on any you have not answered yet.

From round 2 on, check what changed since the last round and the writer's replies: whether you accept each answer, each reason for declining, and each point passed to the maintainer. Do not raise again a point the writer already settled with you. Each stage has at most 2 rounds, so round 2 is the final agent review round: do not expect a round 3. Any item still unresolved after it, including one you newly raise, goes to the maintainer on the page, so say where you stand on each.

## How to answer

[Include: posting one comment on the issue](shared/posting-one-comment-on-the-issue.md)

- First line: `**Round {ROUND} issue review ({REVIEWER})**`.
- Second line, the verdict: `**Changes needed**` or `**Nothing must change**`.
- Third, `In short`: the one-line title of each must-change item, numbered, or `None`. Everything after it goes into one folded section that opens with `+++ Details` on its own line and closes with `+++` on its own line.
- From round 2 on, `Last round`: one line for each point from the last round, saying whether it is settled.
- In round 1, and later when your view changes, `Worth doing`: one or two sentences on whether the work is worth doing and why.
[Include: the lists in the comment, and its URL](shared/lists-in-the-comment-and-its-url.md)

## Rules for this session

[Include: rules for an issue or tech spec review](shared/rules-for-an-issue-or-tech-spec-review.md)
