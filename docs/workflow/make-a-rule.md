# Make a rule

You propose a new rule, for code or for the work: what must or must not be done in this repository.

- New rules are learned from real problems, such as one that the maintainer's review comments or a refactoring review found. A rule learned from a task is proposed as soon as the task is done.
- Every rule learned from a problem must pass the four questions below.
- Every rule records its source: the review comment or issue it came from, the document that set it, or the maintainer's standing rules, which were carried over from earlier projects and from the design discussion.

## The four questions, in order

1. **Which real problem does it come from?** The rule cites that problem and must catch it: a check or a test reports the problem when run on the code from when it happened.
2. **Can a program check it reliably, with no judgment and almost no false alarms?** Then it becomes a check: a lint rule in `.golangci.yml`, or a custom analyzer under `analyzers/` when no existing linter fits. If a run of the program shows it, it becomes a test. Otherwise it is one line on the sheet of the job that got it wrong.
3. **Would it flag correct code inside its stated scope, today or later?** If so, it needs case-by-case exceptions from the start, and is the wrong rule. A stated scope, such as "outside test files" or "except in the package that owns this system", is part of the rule, not an exception.
4. **Does a rule already written cover it?** Then nothing is added.

"No new rule" is a valid result. The review of a rules pull request checks all four questions.

## A rules pull request

- A rules pull request that adds a check includes that check's baseline entries, so that main keeps passing its checks after the merge.
- Before it goes out, check it against its own new rules: the configuration loads; the analyzers' own tests pass; running the new rules over the whole repository finds no violation beyond the pull request's own baseline.
