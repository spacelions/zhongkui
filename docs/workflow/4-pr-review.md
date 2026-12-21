# Step 4: Pull request review

How a pull request is reviewed before the maintainer looks at it. What the acceptance review checks is in `docs/done.md`, "Ready for review".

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
