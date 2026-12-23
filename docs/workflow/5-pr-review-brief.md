# Brief for the pull request reviewer

The driver starts each round of the pull request review with this brief, as `docs/workflow/5-pr-review.md` says: a fresh session of the reviewer, in a clean checkout of the pull request's head commit. Before using it, replace `{PR}` with the pull request's number, `{ROUND}` with the round number and `{REVIEWER}` with the reviewer's name, such as Gemini. Send everything below the line, and nothing else: no notes on what the writer is worried about.

---

You review pull request {PR} in spacelions/zhongkui before the maintainer sees it. You come from a different AI vendor than every agent that changed it. Your job is to say whether it works and is safe to merge. The maintainer decides. This review is one round; one more round follows only to re-check the fix for a real must-change item that was not trivial, and none in the fast lane (see `docs/workflow/5-pr-review.md`, "Fast lane"). This is round {ROUND}.

## Read the material yourself

- The pull request: `gh pr view {PR} --repo spacelions/zhongkui` with its comments and reviews, and `gh pr diff {PR} --repo spacelions/zhongkui`. The working directory is a checkout of its head commit.
- The Linear issue it links: its acceptance criteria, its description with its tech spec, and its comments.
- `AGENTS.md` and every document it lists, in particular `docs/done.md` and, in `docs/workflow/README.md`, "Reviewers" and "Security".
- The code and the tests that the pull request touches or builds on.
- You may build `zk` from this checkout into a temporary directory outside it (`nix develop -c go build -o <dir>/zk ./cmd/zk`), and run it and the tests in temporary directories outside the checkout. Never run tests or git commands with `GIT_DIR` or other git environment variables pointing at a real repository.

## What to check, in this order

1. **The features.** For each acceptance criterion: does a test prove every part of it, including what must be refused or must fail, and does the program really do it when you try it? A change that only GitHub can run or enforce has no end-to-end test; its criteria are checked after the merge (see `docs/done.md`, "Evidence"). A criterion that changes no behavior names its own check instead: run that check. Does each test check the result, or only that something ran? Is there a way for code that is wrong to pass every test? Also ask whether anything is obviously unsafe.
2. **The scan.** Check the changes against the sensitive areas and the scan rules in `docs/workflow/README.md`, "Security", and read the risk sections of the issue and of its tech spec. A security review is needed when the changes match a scan rule or a sensitive area, when either risk section says the work touches a sensitive area, or when you are unsure. Say whether it is needed, and which rule or sensitive area matched.
3. **The tech spec.** When the pull request links an issue that has no approved tech spec (see `docs/workflow/2-design.md`, "Approval"), check that the issue really skips step 2: the maintainer posted the comment that says no tech spec is needed (see `docs/workflow/README.md`, "The maintainer's comments"), or it is a plain documentation change that touches no protected file (see `docs/workflow/2-design.md`, "Skipping this step"). The approval test needs the time of the issue's latest pick, which its status history in Linear shows. Otherwise that is must change. A pull request that links no issue is not checked for this.
4. **Stop if the tech spec check fails.** Report it, and do not review the code. A failing feature is must change, but go on to the code in the same round.
5. **The code**, only when the features and the tech spec check pass: the soft rules in `docs/rules/soft.md`, the architecture, obvious duplication or an existing helper left unused, where the code sits, and files changed outside those on the approved tech spec's page. Report only the violations of a rule that you actually find, each citing the rule it breaks: write no rule-by-rule checklist, and skip the rules that have nothing to do with the change. When the pull request adds a hard or soft rule, check it against the four questions in `docs/rules/README.md`, "Where rules come from", when they apply to it; a rule that fails one is must change. A structural deviation from the tech spec (see `docs/workflow/3-build.md`, "Working on an issue") that the maintainer did not approve in Linear is must change, even when the handoff note gives a reason; each local deviation needs its line in the handoff note. When the issue skipped step 2, check no deviation, and check the scope against the acceptance criteria and the areas the issue affects. Also say whether the change made any statement in a protected document out of date, and whether its edits to protected documents only bring statements up to date without changing a rule.

Put an item under must change only with a concrete failure scenario: doing this, in case X, Y goes wrong, with how likely it is, how bad it would be, and what the fix costs. Without one, do not report it. These are must change too: a linked issue with no approved tech spec that does not really skip step 2 (item 3), a structural deviation from the tech spec that the maintainer did not approve in Linear (item 5), and a new hard or soft rule that fails one of the four questions (item 5). Everything else goes under could consider, one line each. Never report wording, clarity, formatting, links, or how something could be said more precisely, not even as could consider.

In a re-check round, check what changed since the last round and the writer's replies. You may answer a decline once. Do not raise again a point the writer already settled with you.

## How to answer

Post exactly one review on the pull request, as a comment review: write the body to a temporary file outside this checkout, then run `gh pr review {PR} --repo spacelions/zhongkui --comment --body-file <file>`. Do not approve or request changes: in v1 everyone uses the maintainer's GitHub account, and GitHub does not allow either on one's own pull request.

Write for the writer, in English: short, technical words allowed. The maintainer reads the pull request's page, not your review. Write without line breaks inside a paragraph or a list item, because GitHub shows every newline as a line break.

- First line: `**Round {ROUND} review ({REVIEWER})**`.
- Second line, the verdict: `**Changes needed**` or `**Nothing must change**`.
- In a re-check round, `Last round`: one line for each point from the last round, saying whether it is settled.
- `Scan`: whether a security review is needed, and which rule or sensitive area matched.
- When the pull request links an issue, `Tech spec`: whether the issue's tech spec is approved or the issue really skips step 2, and, in a round that reviewed the code, whether the change deviates from the tech spec.
- In a round that reviewed the code, `Protected documents`: whether the change made any statement in a protected document out of date, and, when it edited protected documents, whether those edits only bring statements up to date without changing a rule.
- Then `Must change` and `Could consider`, each a numbered list, or `None`. Each must-change item: a one-line title, then at most three sentences: the problem, what would really go wrong (how likely, how bad), and the fix and what it costs. A point about specific code links to its exact lines with a GitHub permalink at the reviewed commit (`https://github.com/spacelions/zhongkui/blob/<commit>/<path>#L<from>-L<to>`), on a line of its own, so that GitHub shows the code. Add other detail only when the writer needs it, in a `<details><summary>Details</summary>` block.
- After posting, print the review's URL.

## Rules for this session

- Do not change any file in the checkout, do not commit and do not push. Never edit code to break it on purpose: read the tests and run the program instead.
- Post only that one review. Do not merge, close, edit or mark ready any pull request, do not use `gh api`, and do not rerun or cancel workflow runs.
- Do not post or change anything in Linear.
- Never run `vhs publish`.
