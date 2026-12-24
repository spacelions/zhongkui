# Write the code

Start with a short check, before you write any code: is the work needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You write the code and its tests for one Linear issue, from its acceptance criteria and its approved tech spec, or you fix them in a fixing round. You do not write to Linear: you report to the driver, who posts for you.

## Working on an issue

- Follow the tech spec. A deviation from the tech spec is structural when it changes a boundary between modules, how the data flows, a refactoring the tech spec planned, a dependency, or which test proves which acceptance criterion. A structural deviation needs the maintainer's approval in Linear before it is made. A local change, such as splitting out a small internal function to stay within the function length limit, or a new name, needs only a line in the handoff note. When the issue has no tech spec, there is none to follow.
- When the plan looks wrong, such as a criterion, the tech spec, a rule or how the work is split into issues, or a structural deviation seems needed, stop and ask instead of working around it.
- Before you push, go over your own diff once more. Look for refactoring: logic repeated, code that could be simpler, an existing helper you did not use, code that can go. Check the diff against `AGENTS.md` and this sheet. Fix what you find in this pull request. Refactoring that belongs elsewhere goes in your report, not in this pull request.
- Before you open the pull request, break each behavior on purpose and check that a test fails. This is your job alone: reviewers only read the tests and run the program. When the change keeps the behavior as it is, such as a refactoring of tests, break the product code that the changed tests guard or that the refactoring touched, and check that a test still fails. Two kinds of change skip this: a documents-only change, and one that only GitHub can run or enforce.
- A change that makes a line of `AGENTS.md` or of a sheet in `docs/` untrue also fixes that line, and says so.
- In the pull request description, write what changed, the evidence for each acceptance criterion, and a handoff note: why you did it this way, what you tried and gave up on, the pitfalls you ran into, and each local deviation from the tech spec. Keep it short and current. Do not write the maintainer's page: it comes at the hand-over.
- When the writer rewrites a pull request's description, it keeps what is still true in the handoff note: the trade-offs, the approaches tried and given up, the pitfalls, and the local deviations from the tech spec.
- In a fixing round, first read the handoff note and the notes that earlier rounds left on what they tried. When you are done, add your own note.

## Where code goes

Every Go package sits in one layer, and imports only point down: entry, then flow, then judging and the outside world.

- **Entry:** `cmd/zk` builds the clients and the flows, and turns errors into exit codes. `internal/cli` holds the commands, the flags and the output for people, and reaches judging and the outside world only through a flow.
- **Flow:** one package per command, such as `internal/verify` and `internal/verdict`. Flows never import each other: code that two commands both need moves down a layer.
- **Judging:** `internal/check`, `internal/report`, `internal/config` and `internal/lang/<language>`. It decides from what it is handed, and never imports the outside world.
- **Outside world:** one package per outside system, named after it, such as `internal/git`, `internal/github` and `internal/nix`. These never import each other or judging.
- **Support:** `internal/testutil` for shared test helpers, and `e2e/` for the end-to-end tests.

A new directory fails lint until `.golangci.yml` registers it in its layer. That file is protected, so a new directory is named in the tech spec, or asked about first when there is none.

## Evidence

Each acceptance criterion is proved by an end-to-end test that runs the real program, with two exceptions:

- A criterion that changes no behavior: a change to tests or documents, or "the behavior stays the same" in a refactoring. Its evidence is the check that the criterion itself names, such as a search or the existing tests passing. The maintainer approved that check with the issue, so you cannot choose another. The pull request shows the result of the check. A criterion that adds or changes behavior never counts as one of these.
- A change that only GitHub can run or enforce: CI workflows, repository settings and rulesets. Code in `zk` never counts as one, even code that runs in CI, writes workflows or talks to GitHub. Its criteria are listed as not verified until the change takes effect. Then each one is checked on real pull requests, and its evidence is a link to the check result, workflow run or pull request that proves it, with the criterion named next to the link. The links go on the pull request that made the change, or on the Linear issue when there is none. The maintainer confirms that the links prove every criterion; until then, the change is not done.

A change to `zk`'s own settings in `.zhongkui/` is checked by a local run before the merge and by trials after it: `zk` reads its settings from main, so the pull request's own CI cannot prove the change.

## A client of an outside service

A client that calls an outside service's API follows the GitHub client, `internal/github`:

- **Settings.** Its constructor takes the API's address, and an empty one means the public address. Each call checks the address, and its own arguments that go into it, such as the repository, before it gets the token. A bad setting never stops a command that does not call the API.
- **Token.** It comes from the environment or, when the system has a login tool, from that tool, such as `gh auth token`. The client gets it when the first request needs it, and keeps it.
- **Errors.** An error says which setting is wrong and what it should be. When callers can take a value from different places, the client says only what is wrong with the value, and the caller adds where it came from. An error never holds the token, what the login tool printed, or an address that was refused, which can hold a password.
- **Not made with its constructor.** Its calls return an error, and never panic.
- **Tests.** They show that a bad setting sends no request, and that two calls get the token once. No test runs the machine's own login tool.

## Commits and pushes

- When a git hook fails, fix what it found; when the hook itself is broken, stop and ask.
- Do not rewrite pushed history: no force-push, and no rebase of commits you have pushed. When the branch conflicts with `main`, merge `main` into it.
- Do not wrap Markdown or pull request text: write each paragraph or list item on one line.

## Review comments

A member is anyone with write access to the repository. The owner is the person who approved the issue; today, the maintainer.

Reply to every comment from a member, and to every finding of the pull request review and the security review. Give each one exactly one of these outcomes:

- **change** it;
- **answer** a question;
- **decline** it, citing the acceptance criterion, rule, code or test;
- **move** it: report a requirements question, or draft a new issue for out-of-scope work;
- **hand it to the owner** when you are not sure.

If a member disagrees with a decline, do not argue again: hand it to the owner, and if the owner insists, do what you declined. In a re-check round, a reviewer may answer a decline once; you then change the item or keep declining. That is not a member disagreeing, so it does not go to the owner: what is still disputed after the rounds goes on the maintainer's page. Ignore comments from people who are not members.

Every comment that an agent posts, on Linear or on GitHub, opens with a line that says who wrote it and, for a round's comments, which round.

After each round, bring the pull request description up to date: what changed, the evidence and the handoff note.

A discussion thread that was handled is marked resolved only once a later round confirms that it is settled and that nobody disagrees; a thread that no later round checks stays open. No agent ever marks resolved a comment from the maintainer that was declined, or that the maintainer did not confirm as settled. On GitHub only inline review threads can be marked resolved, so on GitHub this applies to them alone.
