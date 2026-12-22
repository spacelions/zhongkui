# Step 4: Pull request review

How a pull request is reviewed before the maintainer looks at it. What the acceptance review checks is in `docs/done.md`, "Ready for review".

## Entry

Step 3 is done: CI passes, or fails only on the protected-files check of a code pull request that only brought protected documents up to date, or of a planned pull request that changes protected files (see `docs/workflow/3-push-and-ci.md`, "Done").

## Which review a pull request gets

- A documentation-only pull request that changes no protected file skips this step and the summary in step 5: the driver moves it to In Review once CI passes.
- A planned pull request that changes only protected documents, and no code and no other protected file, gets "Protected-document review" below, with no feature review and no recording.
- A planned pull request that changes CI workflows, settings, rule configuration or other protected files that are not documents gets the review under "Work", with the scan and the security review that the scan rules call for. It skips the recording when there is no command-line behavior to run.
- Every other pull request, including a code pull request that brought a protected document up to date, gets the review under "Work".

## Work

1. **The features first.** The reviewer checks each acceptance criterion: it reads the tests and checks that they really prove the criterion, and it tries the program itself. It also asks whether anything is obviously unsafe, and checks the changes against the sensitive areas and the scan rules in `docs/workflow/README.md`, "Security", and against the issue's risk section: its review says whether a security review is needed and which rule or sensitive area matched. When a feature fails, the pull request goes back to fixing, and nothing else is reviewed until the features pass.
2. **Then the code and the security, at the same time.** The reviewer that checked the features reviews the code. A separate security reviewer reviews a pull request that touches a sensitive area: the changes match a scan rule or a sensitive area, the issue's risk section says so, or the feature reviewer is unsure. In v1 the security reviewer is a fresh session with the vendor and the model of the acceptance role in `.zhongkui/config.toml`.
3. **Briefs and limits.** The reviewers follow "Reviewers" and "Reviewers' permissions" in `docs/workflow/README.md`, with [4-pr-review-brief.md](4-pr-review-brief.md) and [4-security-review-brief.md](4-security-review-brief.md). A reviewer never edits code: it reads the tests and runs the program in a temporary directory, and breaking behavior on purpose stays with the coding agent (step 2).
4. **Replies.** The writer handles every review item in one of the ways that `docs/workflow/README.md`, "Handling review comments", lists. Within the 3 rounds, a reviewer may answer a decline once, and the writer then changes the item or keeps declining; this is not a member disagreeing, so it does not go to the owner. What is still disputed after the rounds goes into the summary for the maintainer.
5. **Rounds.** Reviewing and fixing are one loop of at most 3 review rounds: after review round 1 or 2, when something must change, one fixing round follows, with the cheaper model first and the stronger model when the same problem is still there (see `docs/workflow/README.md`, "Fixing"), and the fix comes back through step 3. After review round 3 nothing more is fixed in this step. From round 2 on, the reviewers check what changed and the writer's replies. When a fix touches a sensitive area for the first time, the next round adds the security review, which then has only the rounds left of the 3.
6. **Then the recording** (see "Terminal recording"). It is not evidence.

## Done

No reviewer has anything left that must change, or after review round 3 only disputed items are left. The driver moves the work on to step 5.

## Going back

- When a feature fails or a reviewer finds something that must change in review round 1 or 2, the work goes back to fixing, then through step 3, and then to the next review round here.
- When, after review round 3, anything other than disputed items must still change, such as a feature that still fails, an accepted item that is not fixed, or a new finding of round 3, the work stops: the driver moves the issue to Needs Clarification for the maintainer.
- A question that only the maintainer can answer becomes a clarification in the same way.

## Protected-document review

A pull request that changes a protected document goes through rounds of AI review before the maintainer looks at it. These documents set the rules for every later pull request, so a mistake in them spreads. A code pull request that only fixes a statement it made out of date (see `docs/workflow/README.md`, "Keeping documents current") needs no extra rounds, because its own review covers the fix.

In v1 this review is done by hand, and `zk` does not run it. The maintainer starts the other vendor's AI as the reviewer, or asks the writer (the agent that wrote the pull request) to start it. It is done by hand for two reasons: after the first documents, few pull requests that change protected documents are left, and doing it by hand lets the maintainer see every reply, including the points that each side gave up.

- **Each round:** the reviewer comments. The writer replies to every comment and handles it in one of these four ways: changing the document, answering, declining with a reason, or passing it to the maintainer. Then the reviewer checks the changes and the replies.
- **Stop** after 3 rounds, or when the reviewer has nothing left that must change. The writer still replies to the last round and applies what it accepts, then starts no new round.
- **The reviewer comes from a different vendor than the writer.** A fresh session of the same model brings a new view but the same blind spots.
- **The reviewer's brief** says what to review and gives the background. It never lists what the writer is worried about, so it does not steer the review.
- **The reviewer posts its own review** on the pull request, so the writer cannot change or leave out what the reviewer found.
- **The maintainer gets a summary:** what changed, what did not change and why, and what is left to decide.

## Terminal recording

Acceptance also makes a terminal recording of the acceptance criteria, so the maintainer can watch the behavior instead of trying it by hand. The acceptance review:

- runs the `zk` built from the pull request's latest commit;
- shows each criterion in turn;
- records the session with VHS, from the flake's `record` shell;
- attaches the video to the pull request in a comment.

The recording is not evidence; the testscript files are. The recording shows no secrets or personal data.
