# Make a rule

You propose a new rule, for code or for the work: what must or must not be done in this repository.

- New rules are learned from real problems, such as one that the maintainer's review comments or a refactoring review found. A rule learned from a task is proposed as soon as the task is done.
- Every rule learned from a problem must pass the four questions below.
- Every rule records its source: the review comment or issue it came from, the document that set it, or the maintainer's standing rules, which were carried over from earlier projects and from the design discussion.

## The four questions, in order

[Include: the four questions for a new rule](shared/four-questions-for-a-new-rule.md)

"No new rule" is a valid result. The review of a rules pull request checks all four questions.

## A rules pull request

- A rules pull request that adds a check includes that check's baseline entries, so that main keeps passing its checks after the merge.
- Before it goes out, check it against its own new rules: the configuration loads; the analyzers' own tests pass; running the new rules over the whole repository finds no violation beyond the pull request's own baseline.
