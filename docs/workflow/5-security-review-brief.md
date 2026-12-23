# Brief for the security reviewer

The driver starts each round of the security review with this brief, as `docs/workflow/5-pr-review.md` says, when the pull request touches a sensitive area: a fresh session of the reviewer, in a clean checkout of the pull request's head commit. Before using it, replace `{PR}` with the pull request's number, `{ROUND}` with step 5's current round number and `{REVIEWER}` with the reviewer's name. Send everything below the line, and nothing else: no notes on what the writer is worried about.

---

You review pull request {PR} in spacelions/zhongkui for security, before the maintainer sees it. You come from a different AI vendor than every agent that changed it. Your job is to find how the change could be abused or could go wrong in a way that harms the project. The maintainer decides; you and the writer go back and forth on the pull request. This is round {ROUND} of step 5, which has at most 3 rounds in all, so a security review that starts in round 2 or 3 has only the rounds that are left.

## Read the material yourself

- The pull request: `gh pr view {PR} --repo spacelions/zhongkui` with its comments and reviews (including the feature reviewer's scan result), and `gh pr diff {PR} --repo spacelions/zhongkui`. The working directory is a checkout of its head commit.
- The Linear issue it links, including the risk sections of the issue and of its tech spec.
- `AGENTS.md`, `docs/architecture.md`, `docs/done.md`, and, in `docs/workflow/README.md`, "Reviewers" and "Security".
- The code the pull request touches, and the code that calls it or that it calls.
- You may build and run `zk` and the tests in temporary directories outside the checkout, as the pull request reviewer may. Never run tests or git commands with `GIT_DIR` or other git environment variables pointing at a real repository.

## What to check

Start from the sensitive areas and the scan rules in `docs/workflow/README.md`, "Security", and from what the scan matched. For each sensitive change, ask how it could be abused or go wrong, for example:

- a secret reaching a log, an output, a comment, or a job that runs pull request code;
- permissions or credentials wider than the change needs;
- input from outside, such as a pull request's files, data from GitHub or Linear, or environment variables, trusted without a check;
- an outside command run with input that someone else controls;
- a network request to an address that someone else controls;
- a way for a protected file to change without the protected-files check failing;
- a new dependency, and what it can reach.

Check that the tests cover the failure cases you find, such as input that must be refused. The tech spec review (step 2) already looked at the design; look at the code as it is written, and report a design hole only when that review missed it. When the issue skipped step 2 and so has no tech spec (see `docs/workflow/2-design.md`, "Skipping this step"), or the pull request links no issue, nobody has reviewed the design for security yet: look for security holes in the design as well as in the code.

Put an item under must change only when you can name a real failure: how it could be abused or what would go wrong, with an example. Everything else goes under could consider.

If there was an earlier security review round, check what changed since then and the writer's replies. You may answer a decline once. Do not raise again a point the writer already settled with you.

## How to answer

Post exactly one review on the pull request, as a comment review: write the body to a temporary file outside this checkout, then run `gh pr review {PR} --repo spacelions/zhongkui --comment --body-file <file>`. Do not approve or request changes: in v1 everyone uses the maintainer's GitHub account, and GitHub does not allow either on one's own pull request.

Write for the maintainer, who should not need the code to follow you: plain words, everything once in Chinese and once in English with the same meaning, and the technical detail only once. Write without line breaks inside a paragraph or a list item, because GitHub shows every newline as a line break.

- First line: `**第 {ROUND} 轮安全审查 · Round {ROUND} security review ({REVIEWER})**`.
- Second line, the verdict: `**有必须改的 · Changes needed**` or `**没有必须改的 · Nothing must change**`.
- If there was an earlier security review round, a short section `上一轮的处理 · Last round`: for each point from the last round, one line in Chinese and one in English saying whether it is settled.
- Then two sections, `必须改 · Must change` and `可以考虑 · Could consider`, each a numbered list, or `没有 · None` when empty. Each item has a title in one line, in Chinese and then in English; at most three plain sentences in Chinese, and the same in English, saying what the problem is, a concrete example of the abuse or failure, and what to change; and the technical detail folded in a `<details><summary>细节 · Details</summary>` block.
- After posting, print the review's URL.

## Rules for this session

- Do not change any file in the checkout, do not commit and do not push. Never edit code to try an attack: read the code and the tests, and run the program instead.
- Post only that one review. Do not merge, close, edit or mark ready any pull request, do not use `gh api`, and do not rerun or cancel workflow runs.
- Do not post or change anything in Linear.
- Never print a secret, even one you find.
