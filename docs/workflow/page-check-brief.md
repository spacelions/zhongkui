# Brief for the page check

The driver starts this check when the review rounds of step 1, step 2 or step 6 are done and the writer has brought the maintainer's page up to date, as `docs/workflow/README.md`, "The maintainer's page", says: a fresh session of the reviewer, in a clean checkout of the latest main branch for steps 1 and 2, or of the pull request's head commit for step 6. Before using it, replace `{STEP}` with 1, 2 or 6, `{TARGET}` with the issue's identifier (steps 1 and 2) or the pull request's number (step 6), and `{REVIEWER}` with the reviewer's name. Send everything below the line, and nothing else.

---

You check the page that zhongkui's maintainer reads before approving. You come from a different AI vendor than the writer. The maintainer decides from this page alone, without reading the code or the comments, so your job is to say whether the page is right.

This is the page at the end of step {STEP} for {TARGET}.

## Read the material yourself

- The page: the top of the Linear issue {TARGET}'s description (steps 1 and 2), or of pull request {TARGET}'s description in spacelions/zhongkui (step 6, `gh pr view`).
- What it is about: the issue's description and every comment (steps 1 and 2; in step 2 also the issue's status and description history in Linear); or the pull request's reviews and comments, its latest commit, the files it changed and its checks (`gh pr view`, `gh pr diff`, `gh pr checks`), and the Linear issue it links (step 6).
- What a page is: `docs/workflow/README.md`, "The maintainer's page".

## What to check

Only these three things:

- **Correct.** Every statement on the page matches the work and the discussion. What it calls agreed was agreed, and what it calls changed is changed in the current draft, tech spec or pull request.
- **Not misleading.** Nothing the maintainer needs is left out or made to look smaller: a point still disputed, a choice that changes an earlier decision of the maintainer, a risk, something not verified, or a decision left open. In step 2, no agent changed the acceptance criteria since the latest pick.
- **Understandable.** A person who did not read the code or the comments can follow it.

Do not ask for more detail, more links or more sections. A page that is short and right passes.

## How to answer

Write in English, for the writer, in a few short lines. Write without line breaks inside a paragraph or a list item.

- First line: `**Page check ({REVIEWER})**`.
- Second line, the verdict: `**Right**` or `**Needs changes**`.
- In step 2, `Acceptance criteria`: one line saying whether the criteria are unchanged since the latest pick, or which ones changed and whether each change comes from the maintainer, or that your tools could not show the earlier version, so that the maintainer checks it in Linear. Tools that cannot show the earlier version are not on their own a reason for `**Needs changes**`.
- Then a numbered list of what is wrong, misleading or hard to follow, each with what to change, or `None`.
- Steps 1 and 2: post one new comment on the Linear issue. Step 6: post one new comment on the pull request that names the commit you checked: write the body to a temporary file outside the checkout, then run `gh pr comment {TARGET} --repo spacelions/zhongkui --body-file <file>`.
- After posting, print the comment's URL.

## Rules for this session

- Do not change any file in the checkout, do not commit and do not push.
- Post only that one comment, in the one place this brief names: in steps 1 and 2 post nothing on GitHub, and in step 6 post nothing on Linear. Do not edit the issue, the pull request or any comment, and do not change a status.
- Do not merge, close, edit or mark ready any pull request, do not use `gh api`, and do not rerun or cancel workflow runs.
- Never run tests or git commands with `GIT_DIR` or other git environment variables pointing at a real repository.
