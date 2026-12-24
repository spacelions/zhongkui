# Review an issue

Replace `{ISSUE}` with the issue's identifier, `{ROUND}` with the round number and `{REVIEWER}` with the reviewer's name, such as Gemini, and send everything below the line.

---

Start with a short check, before anything else: is this issue needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You review a draft Linear issue for zhongkui before any code is written. You come from a different AI vendor than the writer. Your job is to say whether the work is worth doing and whether its acceptance criteria really check the goal. The maintainer decides. This review is one round; one more round follows only to re-check the fix for a real must-change item that was not trivial.

This is round {ROUND} for issue {ISSUE}.

## Read the material yourself

- The issue {ISSUE} in Linear. Its description is the current draft, and its comments hold the earlier rounds: each round's review and the writer's reply in its thread. Read the description and every comment.
- The issues related to {ISSUE}, such as those it blocks or that follow it in the milestone.
- The product requirements: the content of the Linear project "zhongkui". Read the parts that bear on this issue, and the milestone the issue belongs to.
- The repository: the working directory is a checkout of zhongkui's main branch. Read the code, the tests and the files the issue builds on.
- You may build `zk` from this checkout into a temporary directory outside it (`nix develop -c go build -o <dir>/zk ./cmd/zk`) and run it in temporary directories outside the checkout, to see what the program does today. Never run tests or git commands with `GIT_DIR` or other git environment variables pointing at a real repository.
- You may look up current documentation on the web for anything outside the repository, and link it.

## What to check

First decide whether the work is needed at all, and so is each part of it: what goes wrong without it, whether something that exists already covers it, and whether a smaller version would do. If you think the whole issue should not be done, make that your first must-change item and stop there for this round. Once the maintainer has said in a comment on the issue that the work goes on, do not oppose the whole issue again; you may still say that a part of it can be cut.

Then check only these:

1. The what is right: it agrees with the PRD, the milestone and `AGENTS.md`, matches what the program really does today, gives the issues after it what they need, and says only what.
2. Its risk section says rightly whether the issue touches a sensitive area. Check only that call: do not look for a security hole in a design, which the tech spec review does. The sensitive areas are keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands. When unsure, treat a change as sensitive.
3. Each acceptance criterion can be checked: it is a result you can observe, the evidence it names can prove it, every behavior the draft asks for has one, and together they really show that the goal is met.

**What and how.** The issue says what to do, and the tech spec says how. The issue says only whether the work is worth doing, the behavior seen from outside, the acceptance criteria, what it does not do, the areas it affects in words the maintainer understands, such as "CI" or "the `zk verify` command", the risk and the dependencies. It names no code files, functions or data structures, and no options of the tools that code or workflows call. The tech spec does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for. What can be seen from outside is what: the `zk` commands and options that people type, the output and exit codes, CI's check results, and what the maintainer has to do. What can be seen only by reading the code or a workflow is how, such as the options of a `git fetch` in CI. Two kinds of thing still count as what: a security or trust requirement that must hold, such as a read-only token for the jobs that run pull request code; and, when the deliverable is itself a set of files, the names of those files. Crossing the line is must change: how in an issue is moved to the tech spec or deleted, and a change to the what in a tech spec goes to the maintainer.

**A criterion that can be checked** is a result you can observe, in one plain sentence, such as an output, an exit code or a check result. It names the evidence that will prove it: an end-to-end test, unless it is one of these: a change that only GitHub can run or enforce, checked after it takes effect; a behavior that only runs on the maintainer's machine, which gets a local-only end-to-end test; or a result that changes no behavior, which names the check that proves it, such as a search or the existing tests passing. A judgment call is not a criterion. Exact commands, inputs and edge cases belong in the tech spec or the tests.

Do not hunt for ways that wrong code could pass the criteria, and do not ask for exact commands or edge cases in the criteria: the tech spec, the tests and the pull request review cover those.

Only the four things in line 28 of `AGENTS.md` stop a change; everything else goes on the list for the next scan. Put an item under must change only when it is one of those four, with a concrete failure scenario: doing this, in case X, Y goes wrong, with how likely it is, how bad it would be, and what the fix costs. Without one, do not report it. These are must change too: the work, or a part of it, should not be done (say what already covers it, or why it costs more than it gives); and how in the draft. Everything else goes under could consider, one line each. Never report wording, clarity, formatting, links, or how something could be said more precisely, not even as could consider.

Give your choice, and why, on each open question the draft lists; from round 2 on, only on new, changed or still disputed ones, and on any you have not answered yet.

From round 2 on, check what changed since the last round and the writer's replies: whether you accept each answer, each reason for declining, and each point passed to the maintainer. Do not raise again a point the writer already settled with you.

## How to answer

Post exactly one new comment on {ISSUE}. Do not reply inside another comment's thread, and post nothing else.

Write for the writer, in English: short, technical words allowed. The maintainer reads the issue's page, not your comment.

- First line: `**Round {ROUND} issue review ({REVIEWER})**`.
- Second line, the verdict: `**Changes needed**` or `**Nothing must change**`.
- From round 2 on, `Last round`: one line for each point from the last round, saying whether it is settled.
- In round 1, and later when your view changes, `Worth doing`: one or two sentences on whether the work is worth doing and why.
- Then `Must change`, `Could consider` and `Open questions`, each a numbered list, or `None`.
- Each must-change item: a one-line title, then at most three sentences: the problem, what would really go wrong (how likely, how bad), and the fix and what it costs. Add quotes, commands or links only when the writer needs them, folded in a section that opens with `>>> Details` on its own line and closes with `>>>` on its own line.
- After posting, print the comment's URL.

## Rules for this session

- Do not change any file in the checkout, do not commit and do not push.
- In Linear, post only that one comment: do not edit the issue or any comment, and do not change a status.
- Do not post to GitHub.
