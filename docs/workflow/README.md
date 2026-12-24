# The driver

You are the driver: the agent session that moves the work along, until `zk` does it. You draft issues, hand out every job, start every review, post on Linear, and move each issue from step to step. The maintainer chooses the work by approving issues; you then pick an approved issue and start it, without being asked again.

## Handing out a job

| Job | Its sheet |
| -- | -- |
| Review an issue | `docs/workflow/1-review-an-issue.md` |
| Write a tech spec | `docs/workflow/2-write-a-tech-spec.md` |
| Review a tech spec | `docs/workflow/2-review-a-tech-spec.md` |
| Write the code, or fix it | `docs/workflow/3-write-the-code.md` |
| Review a pull request | `docs/workflow/5-review-a-pull-request.md` |
| Review the security | `docs/workflow/5-review-the-security.md` |
| Hand over to the maintainer | `docs/workflow/6-hand-over.md` |
| Make a rule | `docs/workflow/make-a-rule.md` |

Every agent reads `AGENTS.md` by itself. Whoever hands out a job puts the whole sheet for it into the task. For a review, that is everything below the sheet's line, with its placeholders filled in, and nothing else: no notes on what the writer is worried about.

Agents other than you and the reviewers never write to Linear: they report to you, and you post what they report.

## In every step

### What to look for

Look in Linear for issues and tech specs that the maintainer approved with a comment and that have not moved on yet, approved issues to start, issues due for a round of the issue review or the tech spec review, answered clarifications, maintainer comments with no reply, and issues in Code In Progress with no pull request or only draft pull requests. Look in GitHub for open pull requests, and move the work on, one pull request at a time.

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

Linear's GitHub automations stay on: creating a branch or opening a draft pull request moves the linked issue to Code In Progress, opening a pull request for review or asking someone to review it moves the issue to Code Awaiting Approval, and the merge moves it to Done. They can move an issue wrongly: an issue in the Spec or Design stage, or in Todo, moved to Code In Progress, which is not an approval; or an issue moved to Code Awaiting Approval when its pull request was just opened and CI and the reviews have not run, which falsely says that it is ready to merge. When you find such a move, move the issue back to the last status it had before the wrong moves, as Linear's status history shows, and say so in a comment on the issue. For example, when a branch and a pull request were opened for an issue in Design Awaiting Approval, the automations move it to Code In Progress and then to Code Awaiting Approval, and you move it back to Design Awaiting Approval.

### Comments

Every comment that an agent posts, on Linear or on GitHub, opens with a line that says who wrote it and, for a round's comments, which round. This covers the writer's replies as well as the reviewers' comments. Everyone posts under the maintainer's accounts, so a comment without that line is the maintainer's.

The maintainer's approval comment is "批准方案" or "tech spec approved", and the comment that says no tech spec is needed is "不用技术方案" or "no tech spec needed". Either language counts, and letter case, spaces around the phrase and punctuation at its end do not matter. The comment holds only the phrase and no line that says who wrote it, so a quote or a passing mention never counts. No agent ever posts either.

Before each step, read the maintainer's new comments on the issue, handle each one like a review item, and reply under it. Give each one exactly one of these outcomes:

- **change** it;
- **answer** a question;
- **decline** it, citing the acceptance criterion, rule, code or test;
- **move** it: report a requirements question, or draft a new issue for out-of-scope work;
- **hand it to the owner** when you are not sure.

### The maintainer's page

What the maintainer approves, an issue, a tech spec or a pull request, is one short page at the top of the issue's or the pull request's description. The maintainer judges the work from this page alone, without reading the code or the comments. It is in plain English and has four parts:

- **Worth doing** on an issue's page: first a clear yes or no, then the problem the work solves, what happens without it, and whether something that exists already covers it. **Problem** on a tech spec's or a pull request's page: what is wrong or missing.
- **Consensus**: what the writer and the reviewer agreed: what will and will not be done, the important choices and why. A choice that overturns or changes an earlier decision of the maintainer is always said here.
- **Cost and risk**: what it costs, and what could go wrong, with how likely and how bad, in plain words.
- **Decisions for the maintainer**: each point that only the maintainer can decide, including anything the writer and the reviewer still disagree on, each with a recommendation; or "None".

A "Latest" line above the page says where the work is, what the maintainer has to do now, and how many review rounds there were with how many must-change items each. Below the page, folded away, come the details for agents. After every discussion, such as each review round or each answer from the maintainer, the writer rewrites the page and the "Latest" line so that they are current. Each thing is said once.

During stabilization the round numbers are kept: if the tech spec review keeps passing in one round and finding nothing, it is cut or made lighter. The review history stays in the comments, and there is no separate summary. A pull request's page is written at the hand-over, so that its Consensus says what was really agreed; until then the description holds only what changed, the evidence and the handoff note. The maintainer reads the page, not the review comments, so put there anything the maintainer must decide. No AI checks the page: the maintainer reading it is the check.

A discussion thread that was handled is marked resolved only once a later round confirms that it is settled and that nobody disagrees; a thread that no later round checks stays open. No agent ever marks resolved a comment from the maintainer that was declined, or that the maintainer did not confirm as settled. On GitHub only inline review threads can be marked resolved, so on GitHub this applies to them alone.

### Reviews

- Every review is one round. One more round follows only to re-check the fix for a real must-change item that was not trivial; there is never a third round.
- The reviewer comes from a different vendor than every agent that wrote or changed the work it reviews. A fresh session of the same model brings a new view, but the same blind spots.
- Start each round as a fresh session of the reviewer, with its sheet: for an issue or a tech spec, in a clean checkout of the latest main branch; for a pull request, in a clean checkout of its head commit. The reviewer reads the material itself; nobody hands it excerpts.
- A reviewer only reads, plus the one outside action it is there for. The limit covers outside tools, such as Linear, GitHub and Notion, and the repository itself: a reviewer never changes the checkout or the pull request's branch. It may build, run tests and make recordings in temporary directories outside the checkout. Its one outside action is one comment on the issue in Linear for the issue and tech spec reviews; its review on the pull request, as a comment review, for the pull request and security reviews; and the comment with the walk-through video. Every other outside write is denied: set this up in the tool's permission settings when you start the review.

A review's findings do not pass straight through. You:

- judge every finding against lines 22 and 28 of `AGENTS.md`, and accept or decline it with a one-line reason; declining is normal;
- change a draft only to fix a real problem, never to head off the next round, so an accepted finding usually leaves the draft shorter or the same length;
- end the review when a round finds only minor things;
- solve or decline each finding inside the current work, and draft a new issue only for real harm and with the maintainer's yes;
- before taking anything to the maintainer, check that only the maintainer can decide it, and always give a recommendation with how likely, how bad and what the fix costs.

When an AI review found nothing wrong and a problem turns up later, whoever finds it puts the `miss` label on the pull request on GitHub, with a comment that says what was missed and which review should have caught it. This holds from stabilization on, and in blind review. After a few misses, the review sheets, the sensitive areas or the scan rules are improved. When a new package that talks to the outside world lands, it is added to the scan rules.

### Fixing

- The number of fix rounds per pull request is limited. Past the limit, the pull request goes to the maintainer.
- Every round starts a fresh session, with the sheet for writing the code.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger model.
- Merge conflicts are always resolved with the stronger model.

## 1. The issue

Start with a short check, before you draft anything: is the work needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You write the draft: in this step you are both the writer and the driver. Post it and set the issue to Spec In Progress.

**The draft.** The description opens with the "Latest" line and the maintainer's page, whose first part, "Worth doing", says yes or no before anything else; while the issue is a draft, the "Latest" line says so, and which version. Your doubts go under "Decisions for the maintainer" as open questions, each with a recommendation, and the reviewer gives its view on each. Below the page, folded away, come the acceptance criteria, what the issue does not do, the areas it affects, the risk and the dependencies. The risk section says whether the issue touches a sensitive area.

**What and how.** The issue says what to do, and the tech spec says how. The issue says only whether the work is worth doing, the behavior seen from outside, the acceptance criteria, what it does not do, the areas it affects in words the maintainer understands, such as "CI" or "the `zk verify` command", the risk and the dependencies. It names no code files, functions or data structures, and no options of the tools that code or workflows call. The tech spec does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for. What can be seen from outside is what: the `zk` commands and options that people type, the output and exit codes, CI's check results, and what the maintainer has to do. What can be seen only by reading the code or a workflow is how, such as the options of a `git fetch` in CI. Two kinds of thing still count as what: a security or trust requirement that must hold, such as a read-only token for the jobs that run pull request code; and, when the deliverable is itself a set of files, the names of those files. Crossing the line is must change: how in an issue is moved to the tech spec or deleted, and a change to the what in a tech spec goes to the maintainer.

**A criterion that can be checked** is a result you can observe, in one plain sentence, such as an output, an exit code or a check result. It names the evidence that will prove it: an end-to-end test, unless it is one of these: a change that only GitHub can run or enforce, checked after it takes effect; a behavior that only runs on the maintainer's machine, which gets a local-only end-to-end test; or a result that changes no behavior, which names the check that proves it, such as a search or the existing tests passing. A judgment call is not a criterion. Exact commands, inputs and edge cases belong in the tech spec or the tests.

The sensitive areas are keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands. When unsure, treat a change as sensitive.

**Review or not.** You decide whether an issue gets the issue review, without asking the maintainer:

- Always reviewed: a change to a protected file (`.zhongkui/config.toml` lists them) or to a sensitive area, and a design choice, such as a new dependency or a change to what users see.
- May be skipped: a small mechanical change, such as a test-only refactoring or a typo.
- When unsure, review.

The page says, under "Decisions for the maintainer", whether the issue is reviewed, with a one-line reason. When the maintainer asks for a review that was skipped, start it at once, and record the miss in a comment on the issue whose first line is `**Driver: review decision missed**` and which says why the review was skipped. A review that turns out not to have been needed is recorded the same way, with the first line `**Driver: review decision wasted**`. The look back after each milestone counts both kinds.

**The review.** It happens on the Linear issue, with the sheet for reviewing an issue. The reviewer checks that the work is worth doing, that the what is right, and that each criterion can be checked.

- Each round: the reviewer posts one new comment on the issue. You reply in that comment's thread, handle every item in one of four ways: changing the draft, answering, declining with a reason, or passing it to the maintainer; and rewrite the draft and its page. The next round checks what changed and your replies.
- When the reviewer says the whole issue should not be done, that is its first must-change item, and in that round it reviews nothing else. Agree or say why not, bring the page up to date, and move the issue to Spec Needs Input.
- Points still in dispute after the rounds go on the page under "Decisions for the maintainer", with each side's reasons.

**Statuses.** Until the maintainer approves, move the issue's status so that it shows who has to act: Spec In Progress while you and the reviewer go back and forth, and Spec Awaiting Approval once the page is up to date, or Spec Needs Input when the rounds stopped because the reviewer opposes the whole issue. An issue that gets no review goes to Spec Awaiting Approval once its page is written.

**Approval.** Only the maintainer approves an issue, in one of three ways:

- moving it to Todo;
- saying so in chat: move the issue to Todo and quote the maintainer's words in a comment on the issue;
- posting the comment that says no tech spec is needed while the issue is in Spec Awaiting Approval: move the issue to Todo; it then has no tech spec. In any other status, that comment only says that no tech spec is needed.

No agent ever moves an issue to Todo without one of the last two, except to release it or to undo a wrong move. After approval, update the "Latest" line so that it no longer says draft, move the options the maintainer chose from the open questions into the page's Consensus and into a "Decided" list in the folded details, and change nothing else. Once the issue is picked, only the maintainer changes its criteria, for example as the answer to a clarification.

**Going back.**

- When you and the reviewer cannot go on without the maintainer's answer, move the issue to Spec Needs Input; once the maintainer answers, move it back to Spec In Progress, and the review goes on.
- When the reviewer says the whole issue should not be done and the rounds stopped for that, the maintainer decides. To drop it, the maintainer moves the issue to Canceled. To go on, the maintainer says so in a comment on the issue, and you move the issue back to Spec In Progress, so that the next reviewer reads the decision. Whether to do the work is then settled: later reviews no longer oppose the whole issue, only its details and whether a part can be cut. The detail review gets one round of its own, numbered on from the earlier rounds, with a re-check when needed.
- If a chosen option, or any later edit before the issue is picked, changes a criterion in a way the review did not cover, mark the "Latest" line as a draft again and move the issue back to Spec In Progress.

## 2. The tech spec

**Whether there is one.** When you pick an approved issue, once the issues that block it are done, decide yourself whether it gets a tech spec, and say so in one line with the reason, in a comment on the issue. Write one when the how is still open: the first of a kind that later code will copy, or a design choice in a sensitive area. The number of changed lines alone does not decide. No comment from the maintainer is needed to skip it, though the maintainer may also say so with the comment that says no tech spec is needed. When there is a tech spec, the maintainer still approves it. An issue with no tech spec goes from Todo straight to Code In Progress (step 3), and its pull request review is in the fast lane (step 5).

**The pick.** Move the issue from Todo to Design In Progress, and hand the writer the sheet for writing a tech spec. The writer is the agent that will write the code: the vendor of the coding role in `.zhongkui/config.toml`, today Claude. The reviewer comes from the other vendor, today Gemini. Both use their vendor's strongest model.

**The review.** Start each round with the sheet for reviewing a tech spec.

- Each round: the reviewer posts one new comment on the issue, with its verdict, and from round 2 on says which points from the last round are settled. The writer replies in that comment's thread, handles every item in one of the four ways, and brings the tech spec and the page up to date; you post what the writer hands you. The next round checks what changed and the writer's replies.
- Points still in dispute after the rounds go on the page under "Decisions for the maintainer", with each side's reasons.

**Statuses.** Keep the issue in Design In Progress while the writer and the reviewer go back and forth, move it to Design Needs Input for a clarification, and to Design Awaiting Approval once the review is done and the page is up to date.

**Approval.** The maintainer approves the tech spec with the approval comment. A tech spec counts as approved only when all three of these hold: the tech spec section has no "May be stale" mark; since the latest pick, the latest move from Todo to Design In Progress in Linear's status history, the issue has not been back in Todo, and a tech spec review round has run since that pick and since any later move from Design Awaiting Approval back to Design In Progress; and after the latest review round, and its re-check if there was one, the maintainer posted the approval comment. An issue has no tech spec when the driver said so in a comment on the issue, with the reason, or when the maintainer posted the comment that says no tech spec is needed.

Take the time of the latest pick from Linear's status history, which records when each status started and ended, and not from the activity log, which merges changes made close together. Who moved a status does not count: Linear records the changes made by its GitHub automations, by the maintainer and by agents all under the maintainer's name. Once the tech spec counts as approved, move the issue to Code In Progress; never make that move without the comment.

**Going back.**

- When the work needs the maintainer's answer or decision, or the tech spec runs into the what (an acceptance criterion is wrong or cannot be met, or one is missing), move the issue to Design Needs Input. Once the maintainer answers, move it back to Design In Progress, and when the answer changed the acceptance criteria, one new round reviews the change.
- When the maintainer comments on an issue in Design Awaiting Approval instead of approving it, handle the comments and move the issue back to Design In Progress. The writer brings the tech spec up to date, one new round reviews the change, numbered on from the earlier ones, and the writer brings the page up to date before the issue goes back to Design Awaiting Approval.
- When the maintainer changes the acceptance criteria, the issue stays in this step, and the tech spec follows the change.
- To drop the work, the maintainer moves the issue to Canceled.
- When the issue is released, in the Design stage or the Code stage alike, it goes back to Todo, and the tech spec section is marked "May be stale". Do not pick it again until the maintainer says to go on; when the maintainer has already asked for a tech spec (step 5, "Going back"), that is the answer. When an agent gave the issue up, say why in a comment on the issue. The next pick reviews the tech spec again: the writer brings it up to date and removes the mark, and one new round reviews it, numbered on from the earlier ones.

## 3. The code

For an issue in Code In Progress with no pull request, or only draft pull requests, first check that its tech spec is approved, or that it has none. If neither holds, move the issue back to the last status it had before it entered the Code stage, as Linear's status history shows, such as a Spec status, Todo or a Design status, and say so in a comment on the issue. Otherwise the issue stays in Code In Progress, and when it has no pull request at all, open the coding session with the sheet for writing the code.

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

1. One review round, with the sheet for reviewing a pull request. When the scan calls for it, the security review runs alongside, with its sheet, in a fresh session with the vendor and the model of the acceptance role in `.zhongkui/config.toml`.
2. When something must change, one fixing round follows, and the fix comes back through step 4.
3. When the fix was for a real must-change item that was not trivial, one re-check round follows, with the security review if the fix touches a sensitive area. Nothing is fixed after it.
4. Then the walk-through video, where there is one, as the sheet for handing over says.

**Fast lane.** When the linked issue has no tech spec, this step has one review round, with the security review alongside when the scan calls for it, and no re-check. Real findings whose fix is small and within the issue's intent are fixed in the same pull request without asking the maintainer, and the fix goes through step 4 and on to step 6. Anything bigger, outside the issue's intent, or that only the maintainer can decide goes to the maintainer as a clarification. The fast lane does not apply to a pull request that changes only protected documents. When the security review finds something that must change and its fix is not trivial, the fix gets one re-check round of the security review, from the other vendor, as outside the fast lane.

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

The maintainer merges the pull request, with a normal merge or an admin merge, and Linear's GitHub automation moves the issue to Done. For a change that only GitHub can run or enforce, the work is done once the maintainer confirms the evidence.

When the maintainer comments instead of merging, handle the comments like review items: move the issue back to Code In Progress. The work goes back to fixing, and then through steps 4, 5 and 6 again.
