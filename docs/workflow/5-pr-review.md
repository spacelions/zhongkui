# Step 5: Pull request review

How a pull request is reviewed before the maintainer looks at it. What the acceptance review checks is in `docs/done.md`, "Ready for review".

## Entry

Step 4 is done: CI passes, or fails only on the protected-files check of a code pull request that only brought protected documents up to date, or of a planned pull request that changes protected files (see `docs/workflow/4-push-and-ci.md`, "Done").

## Which review a pull request gets

- A documentation-only pull request that changes no protected file skips this step and goes on to step 6 once CI passes.
- A planned pull request that changes only protected documents, and no code and no other protected file, gets "Protected-document review" below, with no feature review and no recording.
- A planned pull request that changes CI workflows, settings, rule configuration or other protected files that are not documents gets the review under "Work", with the scan and the security review that the scan rules call for. It skips the recording when there is no command-line behavior to run.
- Every other pull request, including a code pull request that brought a protected document up to date, gets the review under "Work".

Both reviews that a rules pull request can get, the protected-document review for the rule documents and the review under "Work" for the lint configuration and the analyzers, also check each new hard or soft rule against the four questions in `docs/rules/README.md`, "Where rules come from", when they apply to it. A rule that fails one is must change.

## Work

1. **The features first.** The reviewer checks each acceptance criterion: it reads the tests and checks that they really prove the criterion, and it tries the program itself. For a criterion that changes no behavior, it runs the check that the criterion names (see `docs/done.md`, "Evidence"). It also asks whether anything is obviously unsafe, and checks the changes against the sensitive areas and the scan rules in `docs/workflow/README.md`, "Security", and against the risk sections of the issue and of its tech spec: its review says whether a security review is needed and which rule or sensitive area matched. It also checks that the issue went through step 2 or really skips it: when the pull request links an issue that has no approved tech spec (see `docs/workflow/2-design.md`, "Approval"), the issue must have the maintainer's comment that says no tech spec is needed (see `docs/workflow/README.md`, "The maintainer's comments"), or really be a plain documentation change that touches no protected file (see `docs/workflow/2-design.md`, "Skipping this step"); otherwise that is must change, and no fixing round can fix it: the review stops before the code, and the driver moves the issue to Code Needs Input for the maintainer. A pull request that links no issue, such as a rules pull request, is not checked for this. A failing feature is must change; the reviewer still reviews the code in the same round, so that one round covers everything.
2. **Then the code and the security, in the same round.** The reviewer that checked the features reviews the code. It checks the change against the approved tech spec: a structural deviation (see `docs/workflow/3-build.md`, "Working on an issue") that the maintainer did not approve in Linear is must change, even when the handoff note gives a reason, and each local deviation needs its line in the handoff note. It checks the files changed against the files on the tech spec's page. When the issue skipped step 2, it checks no deviation, and checks the scope against the acceptance criteria and the areas the issue affects. A separate security reviewer reviews a pull request that touches a sensitive area: the changes match a scan rule or a sensitive area, the risk section of the issue or of its tech spec says so, or the feature reviewer is unsure. When the issue skipped step 2, or the pull request links no issue, the security reviewer also looks for a security hole in the design. In v1 the security reviewer is a fresh session with the vendor and the model of the acceptance role in `.zhongkui/config.toml`.
3. **Briefs and limits.** The reviewers follow "Reviewers" and "Reviewers' permissions" in `docs/workflow/README.md`, with [5-pr-review-brief.md](5-pr-review-brief.md) and [5-security-review-brief.md](5-security-review-brief.md). A reviewer never edits code: it reads the tests and runs the program in a temporary directory, and breaking behavior on purpose stays with the coding agent (step 3).
4. **Replies.** The writer handles every review item in one of the ways that `docs/workflow/README.md`, "Handling review comments", lists. In a re-check round, a reviewer may answer a decline once, and the writer then changes the item or keeps declining; this is not a member disagreeing, so it does not go to the owner. After each round, the writer brings the pull request description up to date: what changed, the evidence and the handoff note. The maintainer's page is written in step 6, and what is still disputed then goes there, under "Decisions for the maintainer".
5. **Rounds.** One review round. When something must change, one fixing round follows, with the cheaper model first (see `docs/workflow/README.md`, "Fixing"), and the fix comes back through step 4. When the fix was for a real must-change item that was not trivial, one re-check round follows, with the security review if the fix touches a sensitive area; nothing is fixed after it. In the fast lane there is no re-check (see "Fast lane").
6. **Then the recording** (see "Terminal recording"). It is not evidence.

## Done

The review round, its fixes and any re-check are done, and only disputed items, if any, are left. The driver moves the work on to step 6.

## Going back

- When the review finds something that must change, the work goes to fixing and through step 4, and then to the re-check round when one is due (see "Work", item 5), or on to step 6.
- When the linked issue has no approved tech spec and does not really skip step 2 (see "Work", item 1), the work does not go to fixing, which cannot approve a tech spec: the driver moves the issue to Code Needs Input, and the maintainer decides, for example by posting the comment that says no tech spec is needed, or by asking for step 2: the driver then releases the issue to Todo and picks it again (see `docs/workflow/2-design.md`, "Going back").
- When, after the last round, anything other than disputed items must still change, such as a feature that still fails or an accepted item that is not fixed, the work stops: the driver moves the issue to Code Needs Input for the maintainer.
- A question that only the maintainer can answer becomes a clarification in the same way.

Through this step the issue stays in Code In Progress, and only the driver moves it: to Code Needs Input for a clarification, and back once the maintainer answers. If Linear's GitHub automation moved the issue to Code Awaiting Approval before this step was done, the driver moves it back (see `docs/workflow/README.md`, "Linear statuses").

## Fast lane

When the linked issue is in the fast lane, because the maintainer waived its tech spec (see `docs/workflow/2-design.md`, "Skipping this step"), step 5 has one review round, with the security review alongside when the scan calls for it, and no re-check. Real findings whose fix is small and within the issue's intent are fixed in the same pull request without asking the maintainer, and the fix goes through step 4 and on to step 6. The fast lane applies to pull requests reviewed under "Work", not to planned protected-document pull requests. Anything bigger, outside the issue's intent, or that only the maintainer can decide goes to the maintainer as a clarification.

## Protected-document review

A pull request that changes a protected document goes through rounds of AI review before the maintainer looks at it. These documents set the rules for every later pull request, so a mistake in them spreads. A code pull request that only fixes a statement it made out of date (see `docs/workflow/README.md`, "Keeping documents current") needs no extra rounds, because its own review covers the fix.

In v1 this review is done by hand, and `zk` does not run it. The maintainer starts the other vendor's AI as the reviewer, or asks the writer (the agent that wrote the pull request) to start it. It is done by hand for two reasons: after the first documents, few pull requests that change protected documents are left, and doing it by hand lets the maintainer see every reply, including the points that each side gave up.

- **Each round:** the reviewer comments. The writer replies to every comment and handles it in one of these four ways: changing the document, answering, declining with a reason, or passing it to the maintainer. Then the reviewer checks the changes and the replies.
- **Rounds:** one round; one more only to re-check the fix for a real must-change item that was not trivial (see `docs/workflow/README.md`, "Reviewers").
- **The reviewer comes from a different vendor than the writer.** A fresh session of the same model brings a new view but the same blind spots.
- **The reviewer's brief** says what to review and gives the background. It never lists what the writer is worried about, so it does not steer the review.
- **The reviewer posts its own review** on the pull request, so the writer cannot change or leave out what the reviewer found.
- **The tech spec check applies here too:** when the pull request links an issue, the reviewer checks that the issue went through step 2 or really skips it, as item 1 under "Work" says.
- **The maintainer reads the page** at the top of the pull request description (see `docs/workflow/6-handoff.md`).

## Terminal recording

Acceptance also makes a terminal recording of the acceptance criteria, so the maintainer can watch the behavior instead of trying it by hand. The acceptance review:

- runs the `zk` built from the pull request's latest commit;
- shows each criterion in turn;
- records the session with VHS, from the flake's `record` shell;
- attaches the video to the pull request in a comment.

The recording is not evidence; the testscript files are. The recording shows no secrets or personal data.
