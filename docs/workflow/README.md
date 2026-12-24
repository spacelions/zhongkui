# zhongkui workflow

This folder says how work on an issue moves through zhongkui: one document for each step, and below, written once, the rules that more than one step uses. What "done" means for a pull request is in `docs/done.md`. Where a check or command is not built yet, the documents in this folder describe the plan.

## The steps

Work on an issue goes through six steps. Each step's document says when work enters the step, what happens in it, when it is done, where the work goes back to when something goes wrong, and which Linear statuses it uses and who sets them.

1. [Issue review](1-issue-review.md): the other vendor's AI reviews whether the draft issue is worth doing and whether its criteria really check the goal, and the maintainer approves it. Its brief is [1-issue-review-brief.md](1-issue-review-brief.md). The driver decides whether an issue needs this review (see the step's document).
2. [Tech spec review](2-design.md): once the maintainer has approved the issue, the agent that will write the code writes how it will do the work, the other vendor's AI reviews whether that plan works, and the maintainer approves it. Its brief is [2-design-review-brief.md](2-design-review-brief.md).
3. [Build](3-build.md): the coding agent writes the code and its tests, following the approved tech spec, and checks them against `docs/done.md` before it pushes.
4. [Push and CI](4-push-and-ci.md): the git hooks and CI run the hard checks.
5. [Pull request review](5-pr-review.md): the other vendor's AI reviews the features first, then the code and, for a change that touches a sensitive area, the security. Its briefs are [5-pr-review-brief.md](5-pr-review-brief.md) and [5-security-review-brief.md](5-security-review-brief.md).
6. [Hand-over](6-handoff.md): the writer writes the maintainer's page, and the maintainer merges.

When something fails, the work goes back: a failed check or review goes to fixing (see "Fixing"), and a question that only the maintainer can answer becomes a clarification (see "Linear statuses"). Each step's "Going back" section says where.

## Who moves the work

The maintainer acts at five main points: approving an issue, approving a tech spec, answering a clarification, merging a pull request, and confirming the evidence after the merge of a change that only GitHub can run or enforce (see `docs/done.md`, "Evidence"). The maintainer may also comment, and work on the rules, at any time; neither waits for a step.

The maintainer chooses the work by approving issues; the driver then picks an approved issue and starts it, without being asked again (see `docs/workflow/1-issue-review.md`, "Done"). Everything else is moved by the driver too. Until `zk patrol` is built (M5), the driver is the agent session that stands in for `zk`: it writes the issue draft, starts each review, posts on Linear, and moves the work from step to step by hand. Once `zk patrol` runs, it is the driver: it scans Linear for issues and tech specs that the maintainer approved with a comment and that have not moved on yet, approved issues to start, issues due for a round of the issue review or the tech spec review, answered clarifications, maintainer comments with no reply, and issues in Code In Progress with no pull request or only draft pull requests, and GitHub for open pull requests.

For an issue in Code In Progress with no pull request, or only draft pull requests, the driver checks that the issue's tech spec is approved, or that the issue skips step 2 (see `docs/workflow/2-design.md`, "Approval" and "Skipping this step"). If neither holds, it moves the issue back to the last status it had before it entered the Code stage, as Linear's status history shows, and says so in a comment on the issue. Otherwise the issue stays in Code In Progress, and the driver opens the coding session when the issue has no pull request at all.

### The driver filters findings

A review's findings do not pass straight through. The driver:

- judges every finding and accepts or declines it with a one-line reason, using "Reviewers" and "What we defend against" below; declining is normal;
- changes a draft only to fix a real problem, never to head off the next round, so an accepted finding usually leaves the draft shorter or the same length;
- ends the review when a round finds only minor things;
- solves or declines each finding inside the current work, and drafts a new issue only for real harm and with the maintainer's yes;
- before taking anything to the maintainer, checks that only the maintainer can decide it, and always gives a recommendation with how likely, how bad and what the fix costs.

## Linear statuses

The first word of a status says the stage: Spec is the issue review (step 1), Design is the tech spec review (step 2), and Code runs from the build to the merge (steps 3 to 6). The rest says who acts: In Progress, an agent is working; Needs Input, the maintainer has to answer a question or make a decision; Awaiting Approval, the maintainer has to approve, and in the Code stage, approving means merging.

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

A clarification is a question that only the maintainer can answer, or a decision that only the maintainer can make. While it waits, the issue is in its stage's Needs Input status; once the maintainer answers in a comment, the driver moves the issue back to its stage's In Progress status. Only the maintainer approves an issue, approves a tech spec, merges, or cancels an issue. Each step's document says which statuses it uses and who sets them.

Linear's GitHub automations stay on: creating a branch or opening a draft pull request moves the linked issue to Code In Progress, opening a pull request for review or asking someone to review it moves the issue to Code Awaiting Approval, and the merge moves it to Done. They can move an issue wrongly: an issue in the Spec or Design stage, or in Todo, moved to Code In Progress, which is not an approval (see `docs/workflow/2-design.md`, "Approval"); or an issue moved to Code Awaiting Approval when its pull request was just opened and CI and the reviews have not run, which falsely says that it is ready to merge. When the driver finds such a move, it moves the issue back to the last status it had before the wrong moves, as Linear's status history shows, and says so in a comment on the issue. For example, when a branch and a pull request were opened for an issue in Design Awaiting Approval, the automations move it to Code In Progress and then to Code Awaiting Approval, and the driver moves it back to Design Awaiting Approval.

## One standard for done

The coding agent checks its work against `docs/done.md` before it pushes, and the pull request reviewer checks the same standard. There is no second checklist.

## Reviewers

Every review in these steps follows these rules:

- Every review is one round. One more round follows only to re-check the fix for a real must-change item that was not trivial; there is never a third round.
- The reviewer comes from a different vendor than every agent that wrote or changed the work it reviews. A fresh session of the same model brings a new view but the same blind spots.
- The reviewer reads the material itself: the issue, its comments, the pull request, the documents and the code. Nobody hands it excerpts, and its brief never lists what the writer is worried about.
- A review judges whether the work works, never how it is written. An item is "must change" only with a concrete failure scenario: doing this, in case X, Y goes wrong, with how likely it is, how bad it would be, and what the fix costs. A security item must also fall inside "What we defend against". Without such a scenario, nothing is reported. In step 1 it may also be that the work, or a part of it, should not be done: the reviewer then says what already covers it, or why it costs more than it gives. In step 2 it may also be that a part of the approach is not needed: the reviewer then says what simpler way covers it, or why it costs more than it gives. In steps 1 and 2, crossing the line between what and how is also must change (see "What and how"). In step 5, so are a linked issue with no approved tech spec that does not really skip step 2, a structural deviation from the tech spec that the maintainer did not approve (see `docs/workflow/5-pr-review.md`, "Work"), and a new hard or soft rule that fails one of the four questions in `docs/rules/README.md`, "Where rules come from", when they apply to it. Everything else is "could consider", one line each. Reviewers never report wording, clarity, formatting, links, or how something could be said more precisely, not even as could consider. The writer may decline a new edge case that is not worth handling, and says why.
- What each review looks at: an issue, whether it is worth doing and whether its criteria really check the goal; a tech spec, whether its file list reaches the criteria, what fails on error, security, and its design judgments; code, whether it works, its tests, security, and obvious duplication or an existing helper left unused; a rule document, contradictions with other rules, a rule that deadlocks the workflow, and the four questions for each new hard or soft rule, nothing else. A new rule in the lint configuration or the analyzers gets the four questions too.
- Review comments are written for the agents, in English: short, technical words allowed, each item saying the problem, what would really go wrong, and the fix. In step 5, a point about specific code links to its exact lines with a GitHub permalink at the reviewed commit, on its own line so that GitHub shows the code. The maintainer reads the page, not the review comments (see "The maintainer's page"); the driver puts there anything the maintainer must decide.

## What and how

The issue says what to do, and the tech spec says how. The two are kept strictly apart: each is reviewed in its own step, with its own questions, and the maintainer approves each one on its own.

- **The issue says only what:** whether the work is worth doing; the behavior seen from outside; the acceptance criteria; what it does not do; the areas it affects, in words the maintainer understands, such as "CI" or "the `zk verify` command"; the risk; and the dependencies. It names no code files, functions or data structures, and no options of the tools that code or workflows call.
- **The tech spec says only how:** it does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for. When something is wrong with the what, the writer hands it to the maintainer.
- **Where the line is:** what can be seen from outside is what, such as the `zk` commands and options that people type, the output and exit codes, CI's check results, and what the maintainer has to do. What can be seen only by reading the code or a workflow is how, such as the options of a `git fetch` in CI. Two kinds of thing still count as what. The first is a security or trust requirement that must hold, such as a read-only token for the jobs that run pull request code, not building `zk` from a cache that a pull request can write to, or never putting a value from an event straight into a command. The second, when the deliverable is itself a set of files, is the names of those files, as an issue that changes `.golangci.yml` names it.
- **Crossing the line is must change:** in step 1, how in the issue (move it to the tech spec, or delete it); in step 2, a change to the what in the tech spec (hand it to the maintainer).

## Reviewers' permissions

A reviewer only reads, plus the one outside action it is there for. The limit covers outside tools, such as Linear, GitHub and Notion, and the repository itself: a reviewer never changes the checkout or the pull request's branch. It may build, run tests and make recordings in temporary directories outside the checkout. Its one outside action is:

- issue review and tech spec review: post one comment on the issue in Linear;
- pull request review and security review: post its review on the pull request. In v1 this is a comment review, because everyone uses the maintainer's GitHub account, and GitHub does not let the author of a pull request approve it or request changes on it;
- the terminal recording: post the comment with the video.

Every other outside write is denied. The driver sets this up in the tool's permission settings when it starts the review.

## The maintainer's comments

Every comment that an agent posts, on Linear or on GitHub, opens with a line that says who wrote it and, for a round's comments, which round. This covers the writer's replies as well as the reviewers' comments. In v1 everyone posts under the maintainer's accounts, so a comment without that line is the maintainer's.

Two of the maintainer's comments have fixed words, because a program looks for them: "批准方案" or "tech spec approved" approves a tech spec, and "不用技术方案" or "no tech spec needed" says that an issue needs no tech spec (see `docs/workflow/2-design.md`), and on an issue in Spec Awaiting Approval also approves the issue (see `docs/workflow/1-issue-review.md`, "Done"). Either language counts, and letter case, spaces around the phrase and punctuation at its end do not matter. The comment holds only the phrase and no line that says who wrote it, so a quote or a passing mention never counts.

Before each step, the driver reads the maintainer's new comments on the issue, handles each one like a review item, in one of the ways that "Handling review comments" lists, and replies under it. A coding agent still never writes to Linear (see "Asking and reporting"): it hands its reply to the driver, who posts it. Once `zk patrol` runs, it lists the issues with a maintainer comment that has no reply.

## The maintainer's page

What the maintainer approves, an issue, a tech spec or a pull request, is one short page at the top of the issue's description (steps 1 and 2) or of the pull request's description (step 6). A pull request's page is written when the pull request is handed to the maintainer, so that its Consensus says what was really agreed; until then the description holds only what changed, the evidence and the handoff note. The maintainer judges the work from this page alone, without reading the code or the comments. It is in plain English and has four parts:

- **Worth doing** on an issue's page (step 1): first a clear yes or no, then the problem the work solves, what happens without it, and whether something that exists already covers it. **Problem** on a tech spec's or a pull request's page: what is wrong or missing.
- **Consensus**: what the writer and the reviewer agreed: what will and will not be done, the important choices and why; on a tech spec's page, the design judgments and then the files that will change, each with why and what it achieves (see `docs/workflow/2-design.md`, "The page"). A choice that overturns or changes an earlier decision of the maintainer is always said here.
- **Cost and risk**: what it costs, and what could go wrong, with how likely and how bad, in plain words.
- **Decisions for the maintainer**: each point that only the maintainer can decide, including anything the writer and the reviewer still disagree on, each with a recommendation; or "None".

A "Latest" line above the page says where the work is, what the maintainer has to do now, and how many review rounds there were with how many must-change items each. During stabilization these numbers are kept: if the tech spec review keeps passing in one round and finding nothing, it is cut or made lighter. Below the page, folded away, come the details for agents: in an issue, its acceptance criteria and the rest of the draft; in step 2, the tech spec; in a pull request, the handoff note and the rest of the details for reviewers.

After every discussion, such as each review round or each answer from the maintainer, the writer rewrites the page and the "Latest" line so that they are current; on a pull request that has no page yet, it brings the description up to date. Each thing is said once. The review history stays in the comments, and there is no separate summary. Three limits apply:

- In step 2, the writer changes only the "Latest" line, the page, the tech spec and the "Approved issue" section (see `docs/workflow/2-design.md`, "The tech spec"), and never the acceptance criteria.
- When the writer rewrites a pull request's description, it keeps what is still true in the handoff note: the trade-offs, the approaches tried and given up, the pitfalls, and the local deviations from the tech spec.
- A discussion thread that was handled is marked resolved only once a later round confirms that it is settled and that nobody disagrees; a thread that no later round checks stays open. No agent ever marks resolved a comment from the maintainer that was declined, or that the maintainer did not confirm as settled. On GitHub only inline review threads can be marked resolved, so on GitHub this applies to them alone.

No AI checks the page: the maintainer reading it is the check.

## What we defend against

Code here is written by the maintainer and the maintainer's agents. The repository is public, so others can open pull requests, but that is rare and the maintainer reads those closely.

We defend against, in this order:

1. an agent's mistakes: bugs, missing tests, code that does not build. The required checks catch them;
2. an agent gaming the checks to get green: editing tests to pass, loosening configuration, changing protected files, faking results. The judge is `zk` from the main branch, and a change to a protected file needs the maintainer's admin merge;
3. a secret leaking into the public repository: the secrets scan;
4. a dependency with a known vulnerability: the vulnerability scan.

We do not defend against a deliberate, multi-step attack by someone with write access, such as rewriting a workflow on one push to poison a cache and putting it back on the next, or posting a fake failing status that blocks a merge (a faked passing result is not accepted: see `docs/done.md`, "Hard checks in CI"); today only the maintainer has write access, and the maintainer can bypass every check anyway. Nor do we defend against an expert attack on CI: the jobs that run pull request code hold no secret, so the worst case is that one pull request's green checks lie, and its history shows the traces.

What we protect: that the main branch is right; that the maintainer can trust the green checks; and the zhongkui App's private key, used only in a workflow that never runs pull request code. There is no other secret.

A security finding is must change only with a concrete scenario in which an agent's mistake or cheating gets in unnoticed, a secret leaks, or the App's key is exposed. A risk outside this list is recorded, not fixed, unless the fix costs almost nothing.

## Security

Security is checked in five layers:

1. In step 1, the draft's risk section says whether the issue touches a sensitive area, and the reviewer checks only that call. In step 2, the tech spec's risk item says it again for the chosen approach, and the reviewer checks that call; for an approach that touches a sensitive area, the reviewer also asks whether the design has a security hole, within "What we defend against".
2. In step 5, the reviewer that checks the features first scans the actual changes against the sensitive areas and the scan rules below, and says in its review whether a security review is needed and which rule or sensitive area matched. A pull request gets a security review when the changes match a scan rule or a sensitive area, when the risk section of the issue or of its tech spec says it touches a sensitive area, or when the reviewer is unsure; the coding agent cannot decide to skip it. When the issue skipped step 2, or the pull request links no issue, nobody has reviewed the design for security, so the security review also asks whether the design has a security hole.
3. Every review also asks whether anything is obviously unsafe.
4. When unsure, treat the change as sensitive.
5. When something is missed, add to the sensitive areas and the scan rules.

The sensitive areas, to start with: keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands.

The scan rules in v1. A change matches when it:

- changes `.github/workflows/**`, `.zhongkui/**`, `.golangci.yml`, `analyzers/**`, `.gitleaks.toml`, `.gitleaksignore`, `**/.gitattributes`, `hk.pkl`, `flake.nix`, `flake.lock`, `go.mod` or `go.sum`;
- changes `internal/github`, `internal/git`, `internal/verdict`, `internal/nix`, `internal/config` or `internal/check/protected.go`;
- adds or changes code that uses `os/exec`, `net/http`, `os.Getenv` or `os.LookupEnv`, or that reads a token or a file the pull request supplies.

When a new package that talks to the outside world lands, it is added to the scan rules. In v1 the reviewers apply them by reading the changes; no program runs them.

## Misses

When an AI review found nothing wrong and a problem turns up later, whoever finds it puts the `miss` label on the pull request on GitHub, with a comment that says what was missed and which step should have caught it. This holds from stabilization on, and in blind review. After a few misses, the briefs, the sensitive areas or the scan rules are improved.

## Protected files

These files decide how zhongkui judges a change, so a pull request cannot change them quietly:

- the design documents: the brief, the architecture, the definition of done in `docs/done.md`, the workflow documents and the reviewers' briefs in `docs/workflow/`, the rules and `AGENTS.md`;
- zk's own files in `.zhongkui/`: the project configuration and the baseline;
- the rule configuration and the custom analyzers;
- the secrets scanner's configuration and its ignore list, because either one can turn the scanner's rules off;
- git's attribute files (`.gitattributes`), in any directory, because one line in them can hide a change from reviewers in git and on GitHub;
- the environment: the Nix flake and its lock file;
- the CI workflows;
- `hk.pkl`, because CI checks titles with the pull request's own copy of it.

`.zhongkui/config.toml` lists the exact paths.

Any pull request that changes one of these files fails the protected-files check and needs the maintainer's admin merge. Planned changes to these files go in a pull request of their own, never in a code pull request: for example, a documentation pull request from a design discussion, or a rules pull request from `zk rules`. The one exception is a protected document that the pull request itself made out of date (see "Keeping documents current").

A pull request that changes rule files is also checked against its own new rules:

- the configuration loads;
- the analyzers' own tests pass;
- running the new rules over the whole repository finds no violation beyond the pull request's own baseline.

The verdict comment shows how many baseline entries the pull request adds and removes.

Checks always read the rules, the configuration and the baseline from the base branch, the branch that the pull request will merge into, so a pull request cannot loosen the rules it is judged by.

## Keeping documents current

The protected documents are the design documents listed under "Protected files". They hold rules, and the map of the code: which modules exist, what each module owns, and where the reference implementations are. Details that change with the code live in package doc comments, so the pull request that changes the code updates those comments too (see `docs/architecture.md`, "Package comments").

When a pull request makes a statement in a protected document out of date, the same pull request fixes that statement, whether its author noticed it or a review did, but only when the code is right. Any statement that limits what code, an agent or a reviewer may or must do is a rule. Words such as never, only, must, always, do not, no and nothing mark a rule, and everything in `docs/rules/` and `docs/workflow/`, including the reviewers' briefs, is a rule. `docs/architecture.md` and `docs/done.md` also describe the code as it is today, such as which modules exist and which `zk` does the judging, and a code pull request may fix such a statement when it made it out of date. When code breaks a rule, its author changes the code instead of the document, or stops and asks. Changing a rule needs its own documentation or rules pull request first.

The protected-files check fails as usual, and no agent is ever asked to fix that failure. When the only protected files that a code pull request changed are protected documents, `zk patrol` carries on as usual:

- acceptance runs;
- other problems get fixed;
- once everything else is ready, the issue moves to Code Awaiting Approval.

The protected-files check shows that it failed and which documents the pull request changed. The acceptance report says whether those edits only bring statements up to date. The maintainer reads both and admin-merges. In a code pull request, an unplanned change to any other protected file goes to the maintainer straight away, as a clarification.

Until `zk patrol` runs acceptance, the pull request review in `docs/workflow/5-pr-review.md` asks the acceptance report's two questions about the protected documents (see `docs/done.md`, "Ready for review").

## Fixing

- The number of fix rounds per pull request is limited. Past the limit, the pull request goes to the maintainer.
- Every round starts a fresh session. The session first reads the handoff note in the pull request description, and the notes that earlier rounds left on what they tried. When it is done, it adds its own note.
- The first round uses the cheaper model. If the same problem is still there after a round, the next round uses the stronger model.
- Merge conflicts are always resolved with the stronger model.
- In step 5, a fixing round follows the review when something must change; when that fix was not trivial, one more round re-checks it, and nothing is fixed after that (see `docs/workflow/5-pr-review.md`).

## Changing these rules

The rules in this folder change only between milestones (the rules for code may change at any time: see `docs/rules/README.md`, "Where rules come from"), after a look back at the milestone that just ended. During a milestone, what does not work well is written down for that look back. The one exception is a rule that deadlocks the workflow or a security problem: it may change at once, with the maintainer's yes.

## For agents that change files

These rules are for agents that change files in the repository. An agent in a role that changes no files in the repository, such as acceptance, writing or reviewing an issue, writing or reviewing a tech spec, or reviewing a pull request, follows its prompt, the shared rules above, the document for its step and `docs/done.md` instead. An agent that changes files for an issue, in any step, such as a fixing round, also follows `docs/workflow/3-build.md` and `docs/workflow/4-push-and-ci.md`.

### Asking and reporting

To stop and ask, or to report something:

- in an interactive session, tell the maintainer;
- in a run with no one present, end the run and put your question or report in your result, in the format your prompt gives.

Never guess. Never write to Linear yourself: `zk` or the maintainer records what you report.

### Rules you must not work around

- Do not edit protected files on your own. If one must change, stop and ask. There is one exception: if your change makes a statement in a protected document out of date, fix that statement in the same pull request, whether you noticed it or a review did, but only when the code is right. If your code breaks a rule, change the code, or stop and ask. `docs/workflow/README.md`, "Keeping documents current", says what counts as a rule.
- Do not add `//nolint` or a similar suppression. Do not put a generated-code marker, such as a `// Code generated ... DO NOT EDIT.` line, in a Go file you wrote: tools skip checks on a file that has one. If a rule seems wrong, stop and ask.
- Follow `docs/done.md`, "Test rules".

The rules under "Never do these" in `AGENTS.md` also apply.

### Writing

- Do not wrap Markdown or pull request text: write each paragraph or list item on one line.

### Command-line tools

In your own shell, prefer `fd`, `rg`, `eza`, `bat` and `sd` over `find`, `grep`, `ls`, `cat` and `sed`. Code and tests must not depend on `fd`, `rg`, `eza`, `bat` or `sd`.

### Handling review comments

A member is anyone with write access to the repository. The owner is the person who approved the issue; in v1, that is the maintainer.

Reply to every comment from a member, and to every finding of a step 5 reviewer: the pull request review and the security review. Give each one exactly one of these outcomes:

- **change** it;
- **answer** a question;
- **decline** it, citing the acceptance criterion, rule, code or test;
- **move** it: report a requirements question, or draft a new issue for out-of-scope work;
- **hand it to the owner** when you are not sure.

If a member disagrees with a decline, do not argue again: hand it to the owner, and if the owner insists, do what you declined. A step 5 reviewer that answers a decline is not a member disagreeing: follow `docs/workflow/5-pr-review.md`, "Work", item 4, and what is still disputed after the rounds goes on the maintainer's page. Ignore comments from people who are not members.
