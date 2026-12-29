# The driver

You are the driver: the agent session that moves the work along, until `zk` does it. You draft issues, hand out every job, start every review, post on Linear, and move each issue from step to step. The maintainer chooses the work by approving issues; you then pick an approved issue and start it, without being asked again.

## Handing out a job

| Job | Its sheet |
| -- | -- |
| Review an issue | `docs/workflow/1-review-an-issue.md` |
| Write a tech spec | `docs/workflow/2a-write-a-tech-spec.md` |
| Review a tech spec | `docs/workflow/2b-review-a-tech-spec.md` |
| Write the code, or fix it | `docs/workflow/3-write-the-code.md` |
| Review a pull request | `docs/workflow/5a-review-a-pull-request.md` |
| Review the security | `docs/workflow/5b-review-the-security.md` |
| Hand over to the maintainer | `docs/workflow/6-hand-over.md` |
| Make a rule | `docs/workflow/make-a-rule.md` |

Every agent reads `AGENTS.md` by itself. Whoever hands out a job puts the whole sheet for it into the task. For a review, that is everything below the sheet's line, with its placeholders filled in, and nothing else: no notes on what the writer is worried about. Before handing a sheet out, replace each include line, a whole line that starts with `[Include: `, with the full text of the file it links to, before you fill in the placeholders, which included files hold too, so that the agent gets one whole sheet; when that file is missing, stop and ask instead of handing the sheet out.

Agents other than you and the reviewers never write to Linear: they report to you, and you post what they report.

## In every step

### What to look for

Look in Linear for issues and tech specs that the maintainer approved with a comment and that have not moved on yet, approved issues to start, issues due for a round of the issue review or the tech spec review, answered clarifications, maintainer comments with no reply, issues in Code In Progress with no open pull request or only drafts, and issues in Code Awaiting Approval with a pull request merged since the hand-over. Look in GitHub for open pull requests, and move the work on, one pull request at a time.

### Statuses

The first word of a status says the stage: Spec is the issue (step 1), Design is the tech spec (step 2), and Code runs from the code to the merge (steps 3 to 6). The rest says who acts: In Progress, an agent is working; Needs Input, the maintainer has to answer a question or make a decision; Awaiting Approval, the maintainer has to approve, and in the Code stage, approving means merging.

| Status | Linear group | Who acts |
| -- | -- | -- |
| Backlog | Backlog | nobody yet |
| Spec In Progress | Backlog | an agent |
| Spec Needs Input | Backlog | the maintainer answers or decides |
| Spec Awaiting Approval | Backlog | the maintainer approves the issue |
| Todo | Unstarted | an agent starts the issue; after a release, the maintainer says whether to go on |
| Design In Progress | Started | an agent |
| Design Needs Input | Started | the maintainer answers or decides |
| Design Awaiting Approval | Started | the maintainer approves the tech spec, with an approval comment |
| Code In Progress | Started | an agent |
| Code Needs Input | Started | the maintainer answers or decides |
| Code Awaiting Approval | Started | the maintainer merges or comments |
| Done | Completed | nobody |
| Canceled | Canceled | nobody |
| Duplicate | Duplicate | nobody |

A clarification is a question that only the maintainer can answer, or a decision that only the maintainer can make. While it waits, the issue is in its stage's Needs Input status; once the maintainer answers in a comment, move the issue back to its stage's In Progress status. Only the maintainer approves an issue, approves a tech spec, merges, or cancels an issue.

Linear's GitHub automations are off (the maintainer, 2026-12-25), because they moved issues wrongly, for example to Code In Progress before any approval. Creating a branch, opening a pull request and merging one move no status: you move every status yourself, as the steps below say, Done included (step 6). If a status moves by itself, the automations are back on: move the issue back to the last status it had before, as Linear's status history shows, say so in a comment on the issue, and tell the maintainer.

An issue can be split into several pull requests (the maintainer, 2026-12-25). While any of them waits for the merge, the issue is in Code Awaiting Approval, even when an agent works on another one: where a step below moves it to Code In Progress, move it to Code Awaiting Approval instead. A clarification comes first: until the maintainer answers it, the issue is in Code Needs Input. A pull request that goes back to fixing no longer waits for the merge. The issue is Done only after the last one planned.

### Comments

Every comment that an agent posts, on Linear or on GitHub, opens with a line that says who wrote it and, for a round's comments, which round. This covers the writer's replies as well as the reviewers' comments. Everyone posts under the maintainer's accounts, so a comment without that line is the maintainer's.

[Include: the most important first](shared/most-important-first.md)

The maintainer's approval comment is "批准方案" or "tech spec approved", and the comment that says no tech spec is needed is "不用技术方案" or "no tech spec needed". Either language counts, and letter case, spaces around the phrase and punctuation at its end do not matter. The comment holds only the phrase and no line that says who wrote it, so a quote or a passing mention never counts. No agent ever posts either.

Before each step, read the maintainer's new comments on the issue, handle each one like a review item, and reply under it. Give each one exactly one of these outcomes:

[Include: the outcomes for a comment](shared/outcomes-for-a-comment.md)

### The maintainer's page

What the maintainer approves is one short page, and a "Latest" line above it. Both are on the sheet for writing a tech spec, under "The page", and in the same words on the sheet for handing over. An issue's page, which you draft, follows them too.

During stabilization the round numbers are kept: if the tech spec review keeps passing in one round and finding nothing, it is cut or made lighter. The review history stays in the comments, and there is no separate summary. A pull request's page is written at the hand-over, so that it says what was really agreed; until then the description holds only what changed, the evidence and the handoff note. The maintainer reads the page, not the review comments, so put there anything the maintainer must decide. No AI checks the page: the maintainer reading it is the check.

[Include: marking threads resolved](shared/marking-threads-resolved.md)

### Reviews

- Every stage has a hard cap of 2 review rounds: round 1, and at most one round 2, only to re-check the fix for a real must-change item that was not trivial. This holds for the issue review, the tech spec review and the pull request review alike. Agents never start a round 3.
- When round 2, or any later round, still leaves a `Must change` item unresolved, including one it newly raised, stop. Put the item under "Decisions for the maintainer" on the maintainer's page, with both sides' positions and a recommendation, and take it straight to the maintainer. When a real blocker remains, that is, anything other than a disputed item, such as an accepted item that is not fixed or a feature that still fails, move the issue to Spec Needs Input, Design Needs Input or Code Needs Input. When only disputed items remain, which were declined and which the reviewer still holds, the issue goes on to the stage's Awaiting Approval status, for a pull request through the hand-over (step 6).
- Only an explicit instruction from the maintainer starts another round: ordering a redo, changing the criteria, commenting to request changes, asking for a review, or saying to go on with an issue that the reviewer opposed or that was released. Each one starts one new round, numbered on from the earlier ones; only a redo counts from 1 again, with a new cap. Any other answer starts no round: do what it says, bring the page up to date and move the work on. The one automatic exception is in a pull request stack: when a fix in a lower layer changes an upper layer's own diff, that layer gets one more re-check round (step 5).
- The reviewer comes from a different vendor than every agent that wrote or changed the work it reviews. A fresh session of the same model brings a new view, but the same blind spots.
- Start each round as a fresh session of the reviewer, with its sheet: for an issue or a tech spec, in a clean checkout of the latest main branch; for a pull request, in a clean checkout of its head commit. The reviewer reads the material itself; nobody hands it excerpts.
- A reviewer only reads, plus the one outside action it is there for. The limit covers outside tools, such as Linear, GitHub and Notion, and the repository itself: a reviewer never changes the checkout or the pull request's branch. It may build, run tests and make recordings in temporary directories outside the checkout. Its one outside action is one comment on the issue in Linear for the issue and tech spec reviews; its review on the pull request, as a comment review, for the pull request and security reviews; and the comment with the walk-through video. Every other outside write is denied: set this up in the tool's permission settings when you start the review.

A reviewer's effort follows from this table, not from a guess. These tiers are the default, unless the maintainer says otherwise. Before round 1 of a pull request, check the change against the scan rules yourself to pick its tier; the reviewer's own scan still says whether a security review is needed. A pull request that changes only unprotected documentation gets no review, as step 5 says, so it has no tier.

| Tier | Gemini | Claude | Which rounds |
| -- | -- | -- | -- |
| High-risk round 1 | `xhigh` | `high` | round 1 of a pull request that matches `docs/workflow/shared/sensitive-areas-and-scan-rules.md`, changes `AGENTS.md`'s Security rules, or changes a protected file other than the protected documents; a security review running for the first time in round 2 because a fix newly touched a sensitive area; a detail review after the maintainer overrules opposition to an issue; round 1 of a tech spec review; round 1 of a heavy-tier issue review |
| Standard round 1 | `high` | `high` | every other round 1, such as that of a non-sensitive code pull request, of one with more than 150 changed lines of documentation or tests, or of one that changes only other protected documents |
| Low effort | `medium` | `medium` | every round 2 re-check (except a security review running for the first time in round 2, which uses `High-risk round 1`), of an issue, a tech spec, a pull request or its security; a stack's extra re-check after a lower-layer fix (unless it newly touches a sensitive area); any maintainer-ordered re-check round (whereas a redo counts from round 1 again and uses its round 1 tier); round 1 of a non-sensitive pull request that changes only unprotected documentation or tests and has at most 150 changed lines, added plus deleted |

A review's findings do not pass straight through. You:

- judge every finding against what `AGENTS.md` guards against, and the four things that stop a change there, and accept or decline it with a one-line reason; declining is normal;
- change a draft only to fix a real problem, never to head off the next round, so an accepted finding usually leaves the draft shorter or the same length;
- end the review when a round finds only minor things;
- solve or decline each finding inside the current work, and draft a new issue only for real harm and with the maintainer's yes;
- before taking anything to the maintainer, check that only the maintainer can decide it, and always give a recommendation with how likely, how bad and what the fix costs.

When an AI review found nothing wrong and a problem turns up later, whoever finds it puts the `miss` label on the pull request on GitHub, with a comment that says what was missed and which review should have caught it. This holds from stabilization on, and in blind review. After a few misses, the review sheets, the sensitive areas or the scan rules are improved. When a new trust-boundary package covering a sensitive area in `AGENTS.md` lands, it is added to the scan rules.

### Fixing

- The number of fix rounds per pull request is limited. Past the limit, the pull request goes to the maintainer.
- Every round starts a fresh session, with the sheet for writing the code.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger model.
- Merge conflicts are always resolved with the stronger model.

### Stopping and redoing

When the maintainer says that a design or implementation is fundamentally wrong and must be redone, one sentence from the maintainer anywhere is enough. Stop every agent working on that version or built on it, quote the maintainer's decision on the issue, and report at once how far back the redo goes (code, tech spec, or issue), what other work it pauses or affects, and what it costs with a recommendation. When most of an existing pull request's code will be replaced, close it with a link so step 3 starts a fresh coding session on a new pull request (with review rounds counted from 1). Restart from that step in a fresh session: redoing code stays in Code In Progress; redoing the tech spec releases the issue to Todo with the "May be stale" mark, where the maintainer's sentence counts as the word to go on and the next pick starts a fresh tech spec review counted from 1; redoing the issue moves it back to Spec In Progress with the "Latest" line marked as a draft again and any existing tech spec marked "May be stale", requiring a fresh issue review counted from 1 and a new approval before it is picked again.

## 1. The issue

**A small change the maintainer asks for directly.** When the maintainer asks for a small change in their own words, such as in chat, skip creating a Linear issue, the issue review and the tech spec: the maintainer's words are the approval. Use `[SPA-0]` in the commit and pull request titles, quote the maintainer's words in the pull request description, run one pull request review round, plus the security review when the scan in 5a calls for it or the change touches a sensitive area or a protected file other than the protected documents, and hand the pull request to the maintainer to merge. The light and heavy tiers below apply to all other work.

Start with a short check, before you draft anything: is the work needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You write the draft: in this step you are both the writer and the driver. Post it and set the issue to Spec In Progress.

**The draft.** The description opens with the "Latest" line and the maintainer's page, whose first part opens with yes or no on whether the work is worth doing; while the issue is a draft, the "Latest" line says so, and which version. Your doubts go under "Decisions for the maintainer" as open questions, each with a recommendation, and the reviewer gives its view on each. Below the page, folded away, come the acceptance criteria, what the issue does not do, the areas it affects, the risk and the dependencies. The risk section says whether the issue touches a sensitive area.

**What and how** is on the sheets for reviewing an issue, writing a tech spec and reviewing a tech spec.

**A criterion that can be checked** is defined on the sheet for reviewing an issue.

**Review or not.** You decide whether an issue gets the issue review, without asking the maintainer, by its tier:

- Heavy tier, always reviewed: a change to a protected file (`.zhongkui/config.toml` lists them) or to a sensitive area (`AGENTS.md` lists them under "Security"), a new dependency, a new boundary between modules or a new front door that later code will copy, or a design choice, in what users see or in the architecture, where the what is still open.
- Light tier, skipped by default: any other routine, non-sensitive work, such as a bug fix with clear acceptance criteria, an internal cleanup or refactoring within existing boundaries, a change to tests, or a documentation fix. Once the page is written, move the issue straight to Spec Awaiting Approval, with the one-line reason under "Decisions for the maintainer".
- When unsure whether a change touches a sensitive area, treat it as sensitive, as `AGENTS.md` says, and review.

The page says, under "Decisions for the maintainer", whether the issue is reviewed, with a one-line reason. When the maintainer asks for a review that was skipped, start it at once, and record the miss in a comment on the issue whose first line is `**Driver: review decision missed**` and which says why the review was skipped. A review that turns out not to have been needed is recorded the same way, with the first line `**Driver: review decision wasted**`. The look back after each milestone counts both kinds.

**The review.** It happens on the Linear issue, with the sheet for reviewing an issue. The reviewer checks that the work is worth doing, that the what is right, and that each criterion can be checked.

- There are at most 2 rounds, as "Reviews" says: round 1, then at most one round 2 to re-check.
- Each round: the reviewer posts one new comment on the issue. You reply in that comment's thread, handle every item in one of four ways: changing the draft, answering, declining with a reason, or passing it to the maintainer; and rewrite the draft and its page. Round 2, when there is one, checks what changed and your replies.
- When the reviewer says the whole issue should not be done, that is its first must-change item, and in that round it reviews nothing else. Agree or say why not, bring the page up to date, and move the issue to Spec Needs Input.
- After the last round, round 2 at the latest, do not revise the draft for another one. Every item still unresolved, including one that round 2 newly raised, goes straight on the page under "Decisions for the maintainer", with each side's position and your recommendation. Move the issue to Spec Needs Input when a real blocker remains, and to Spec Awaiting Approval when only disputed items remain.

**Statuses.** Until the maintainer approves, move the issue's status so that it shows who has to act: Spec In Progress while you and the reviewer go back and forth, and Spec Awaiting Approval once the page is up to date, or Spec Needs Input when the rounds stopped because the reviewer opposes the whole issue or a real blocker remains. An issue that gets no review goes to Spec Awaiting Approval once its page is written.

**Approval.** Only the maintainer approves an issue, in one of three ways:

- moving it to Todo;
- saying so in chat: move the issue to Todo and quote the maintainer's words in a comment on the issue;
- posting the comment that says no tech spec is needed while the issue is in Spec Awaiting Approval: move the issue to Todo; it then has no tech spec. In any other status, that comment only says that no tech spec is needed.

No agent ever moves an issue to Todo without one of the last two, except to release it or to undo a wrong move. After approval, update the "Latest" line so that it no longer says draft, move the options the maintainer chose from the open questions out of the page's decisions and into a "Decided" list in the folded details, and change nothing else. Once the issue is picked, only the maintainer changes its criteria, for example as the answer to a clarification.

**Going back.**

- When you and the reviewer cannot go on without the maintainer's answer, or a real blocker remains after the last round, move the issue to Spec Needs Input; once the maintainer answers, move it back to Spec In Progress. When the answer changed the criteria or asked for changes, one new round reviews the change. Otherwise the review goes on within its 2 rounds, or, when they have run, you bring the draft and its page up to date and move the issue to Spec Awaiting Approval.
- When the reviewer says the whole issue should not be done and the rounds stopped for that, the maintainer decides. To drop it, the maintainer moves the issue to Canceled. To go on, the maintainer says so in a comment on the issue, and you move the issue back to Spec In Progress, so that the next reviewer reads the decision. Whether to do the work is then settled: later reviews no longer oppose the whole issue, only its details and whether a part can be cut. The detail review is one new round, which that decision starts, numbered on from the earlier rounds. It is therefore round 2 or later, so no re-check follows it, and what it leaves unresolved goes to the maintainer as after any last round. Only the maintainer can ask for another one.
- If a chosen option, or any later edit before the issue is picked, changes a criterion in a way the review did not cover, mark the "Latest" line as a draft again and move the issue back to Spec In Progress.

## 2. The tech spec

**Whether there is one.** When you pick an approved issue, once the issues that block it are done, decide yourself whether it gets a tech spec, by its tier, and say so in one line with the reason, in a comment on the issue:

- Heavy tier, write one: the how is genuinely open, because the work is the first of a kind that later code will copy, sets a new boundary between modules or a new front door, or needs a non-trivial design choice in a sensitive area.
- Light tier, skipped by default: any other routine work, such as a non-sensitive feature, a bug fix, an internal cleanup, a change to tests, or a mechanical update to configuration or documentation. Record the one-line reason in a comment on the issue, and move the issue straight from Todo to Code In Progress (step 3).

The number of changed lines alone does not decide. No comment from the maintainer is needed to skip the tech spec, though the maintainer may also say so with the comment that says no tech spec is needed, and the issue then moves the same way. When there is a tech spec, the maintainer still approves it.

**The pick.** Move the issue from Todo to Design In Progress, and hand the writer the sheet for writing a tech spec. The writer is the agent that will write the code: the vendor of the coding role in `.zhongkui/config.toml`, today Claude. The reviewer comes from the other vendor, today Gemini. The writer uses its vendor's strongest model; the reviewer follows the effort tiers under "Reviews".

**The review.** Start each round with the sheet for reviewing a tech spec.

- There are at most 2 rounds, as "Reviews" says: round 1, then at most one round 2 to re-check.
- Each round: the reviewer posts one new comment on the issue, with its verdict, and from round 2 on says which points from the last round are settled. The writer replies in that comment's thread, handles every item in one of the four ways, and brings the tech spec and the page up to date; you post what the writer hands you. Round 2, when there is one, checks what changed and the writer's replies.
- After the last round, round 2 at the latest, the writer does not revise the tech spec for another one. Every item still unresolved, including one that round 2 newly raised, goes straight on the page under "Decisions for the maintainer", with each side's position and a recommendation. Move the issue to Design Needs Input when a real blocker remains, and to Design Awaiting Approval when only disputed items remain.

**Statuses.** Keep the issue in Design In Progress while the writer and the reviewer go back and forth, move it to Design Needs Input for a clarification or when a real blocker remains after the last round, and to Design Awaiting Approval once the review is done and the page is up to date.

**Approval.** The maintainer approves the tech spec with the approval comment. A tech spec counts as approved only when all three of these hold: the tech spec section has no "May be stale" mark; since the latest pick, the latest move from Todo to Design In Progress in Linear's status history, the issue has not been back in Todo, and a tech spec review round has run since that pick and since any later move from Design Awaiting Approval back to Design In Progress; and after the latest review round, and its re-check if there was one, the maintainer posted the approval comment. An issue has no tech spec when the driver said so in a comment on the issue, with the reason, or when the maintainer posted the comment that says no tech spec is needed.

Take the time of the latest pick from Linear's status history, which records when each status started and ended, and not from the activity log, which merges changes made close together. Who moved a status does not count: Linear records the changes made by the maintainer and by agents all under the maintainer's name. Once the tech spec counts as approved, move the issue to Code In Progress; never make that move without the comment.

**Going back.**

- When the work needs the maintainer's answer or decision, or the tech spec runs into the what (an acceptance criterion is wrong or cannot be met, or one is missing), move the issue to Design Needs Input. Once the maintainer answers, move it back to Design In Progress. When the answer changed the acceptance criteria or asked for changes, one new round reviews the change. Otherwise the review goes on within its 2 rounds, or, when they have run, the writer brings the tech spec and the page up to date and the issue goes on to Design Awaiting Approval.
- When the maintainer comments on an issue in Design Awaiting Approval instead of approving it, handle the comments and move the issue back to Design In Progress. The writer brings the tech spec up to date, one new round reviews the change, numbered on from the earlier ones, and the writer brings the page up to date before the issue goes back to Design Awaiting Approval.
- When the maintainer changes the acceptance criteria, the issue stays in this step, and the tech spec follows the change.
- To drop the work, the maintainer moves the issue to Canceled.
- When the issue is released, in the Design stage or the Code stage alike, it goes back to Todo, and the tech spec section is marked "May be stale". Do not pick it again until the maintainer says to go on; when the maintainer has already asked for a tech spec (step 5, "Going back") or ordered a redo ("Stopping and redoing"), that is the answer. When an agent gave the issue up, say why in a comment on the issue. The next pick reviews the tech spec again: the writer brings it up to date and removes the mark, and one new round reviews it, numbered on from the earlier ones (or counted from 1 when redoing a rejected design, under "Stopping and redoing").

## 3. The code

For an issue in Code In Progress with no open pull request, or only drafts, first check that its tech spec is approved, or that it has none. If neither holds, move the issue back to the last status it had before it entered the Code stage, as Linear's status history shows, such as a Spec status, Todo or a Design status, and say so in a comment on the issue. Otherwise the issue stays in Code In Progress, and when it has no open pull request at all, open the coding session with the sheet for writing the code, for every pull request planned that can be written now, as one stack on `main`. A pull request that changes protected files other than the protected documents, such as lint rules, `zk`'s settings, CI workflows or the analyzers, goes on its own, with only the layers that do not need it. Once it merges, open the coding session for the layers that need it, even while other pull requests of the issue are open; it first rebases any open layer onto `main`. A layer that can be written only after a lower one merges waits for that merge.

- When the coding agent stops and asks, the question becomes a clarification: move the issue to Code Needs Input, and once the maintainer answers, back to Code In Progress, where the work goes on.
- When the work needs something that no issue covers, mark the issue as blocked. The work goes on once the dependency is merged.

From here to the hand-over, the issue stays in Code In Progress, and only you move it: to Code Needs Input for a clarification, and back once the maintainer answers.

## 4. Push and CI

When CI passes every check, move the work on to step 5. A failing protected-files check does not hold this up, as long as every other check passes, in two cases: a code pull request whose only protected files are protected documents that it brought up to date, and a planned pull request that changes protected files, which the maintainer admin-merges. The protected documents are `AGENTS.md` and the sheets in `docs/workflow/`. No agent ever fixes a failing protected-files check. In a code pull request, an unplanned change to any other protected file goes to the maintainer straight away, as a clarification.

When CI fails, first tell whether the tests never started or really failed:

- A job whose tests ran and failed goes to fixing, and the fix comes back through this step.
- A job that failed before its tests started, for example while setting up the environment or because GitHub had an outage, or a job that already passed on the same commit, is run again once, without an agent. If it fails again, a job whose tests never started goes to the maintainer as a clarification, and a job whose tests ran and failed goes to fixing.

## 5. The pull request review

Which review a pull request gets:

- A documentation-only pull request that changes no protected file skips this step and goes on to step 6 once CI passes.
- A planned pull request that changes only protected documents, and no code and no other protected file, gets the review for protected documents on the sheet for reviewing a pull request.
- Every other pull request, including a code pull request that brought a protected document up to date and a planned pull request that changes CI workflows, settings or rule configuration, gets the pull request review, with the security review when the scan calls for it.

**Rounds.**

1. One review round, with the sheet for reviewing a pull request (5a). A pull request gets only this review by default. Launch the security review (5b) too only when the scan in 5a matches a sensitive area or a scan rule in `docs/workflow/shared/sensitive-areas-and-scan-rules.md`, or when the change plainly touches a sensitive area, that scan rules file, `AGENTS.md`'s Security rules, or a protected file other than the protected documents. When unsure whether an area is sensitive, treat it as sensitive, as `AGENTS.md` says. Never launch it speculatively on non-sensitive work, such as a change in a package outside the scan rules that touches no sensitive area in `AGENTS.md` and matches nothing else there. It runs with its sheet, in a fresh session of the reviewer from the other vendor, at the effort that the tiers under "Reviews" give; `[roles.acceptance]` in `.zhongkui/config.toml` is only for `zk`'s own automated runs.
2. When something must change, one fixing round follows, and the fix comes back through step 4.
3. When the fix was for a real must-change item that was not trivial, one re-check round follows, with the security review if the fix touches a sensitive area. Nothing is fixed after it.
4. Then the walk-through video, where there is one, as the sheet for handing over says.

In a stack, when a fix in a lower layer changes an upper layer's own diff while the stack is rebased, that upper layer gets one more re-check round for the change, numbered on from its earlier rounds, with the security review if the change touches a sensitive area.

**Done.** The review round, its fixes and any re-check are done, and only disputed items, if any, are left: move the work on to step 6.

**Going back.**

- When the linked issue has neither an approved tech spec nor a comment that says it has none, the work does not go to fixing, which cannot approve a tech spec: move the issue to Code Needs Input. The maintainer decides, for example by posting the comment that says no tech spec is needed, or by asking for a tech spec: then release the issue to Todo and pick it again.
- When, after the last round, anything other than disputed items must still change, such as a feature that still fails or an accepted item that is not fixed, the work stops: move the issue to Code Needs Input for the maintainer.
- A question that only the maintainer can answer becomes a clarification in the same way.

## 6. Hand-over

Start the hand-over with the sheet for handing over, and link the pull request from the Linear issue. Move the issue to Code Awaiting Approval only when CI's checks pass, apart from the protected-files check in the two cases of step 4, and also:

- the local-only end-to-end tests pass;
- the maintainer's page is up to date for the latest commit, and the walk-through video is posted where there is one;
- every finding in the reviews is handled;
- no clarification is waiting for an answer;
- every comment from a member, anyone with write access to the repository, has been handled.

CI never checks these, so it never waits for the maintainer's machine.

The maintainer merges the pull request, with a normal merge or an admin merge. After the last pull request planned for the issue, you then move the issue to Done; after an earlier one, move it to Code In Progress and go on with the next. For a change that only GitHub can run or enforce, the maintainer also confirms the evidence before you move the issue to Done.

When the maintainer comments instead of merging, handle the comments like review items: move the issue back to Code In Progress. The work goes back to fixing, and then through steps 4, 5 and 6 again.
